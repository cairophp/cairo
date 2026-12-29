<?php
/**
 * offload(): CPU-heavy work on the offload threads, and the loop those
 * threads run.
 */

declare(strict_types=1);

namespace Cairo {

    use Cairo\Internal\Scheduler;

    /**
     * A job for offload() that carries its own input: the object is
     * serialized, sent to an offload thread and run() there. Its class must be
     * loadable on every thread (declared or autoloaded from server.php).
     *
     *     final class Thumbnail implements OffloadTask {
     *         public function __construct(private string $path, private int $width) {}
     *         public function run(): string { ... }
     *     }
     *     $png = offload(new Thumbnail($path, 200));
     */
    interface OffloadTask
    {
        public function run(): mixed;
    }

    /**
     * Run CPU-heavy work on the offload thread pool, so this request thread
     * keeps serving other fibers. The calling fiber suspends until it is done.
     *
     * Code cannot move between PHP threads, so $fn must be an OffloadTask
     * object, a function name or [ClassName::class, 'staticMethod'] that
     * server.php makes available, and the task, $args and the result must be
     * serializable. Closures are not accepted.
     *
     * @param OffloadTask|callable-string|array{0:class-string,1:string} $fn
     */
    function offload(OffloadTask|string|array $fn, mixed ...$args): mixed
    {
        if ($fn instanceof OffloadTask && $args !== []) {
            throw new \InvalidArgumentException('offload() takes no arguments with an OffloadTask; give them to the task');
        }
        if (\Fiber::getCurrent() === null || !Scheduler::running() || Scheduler::instance()->script) {
            if (Scheduler::onStack()) {
                return \Cairo\await(\Cairo\async(static fn (): mixed => offload($fn, ...$args)));
            }
            // already off the request threads, or in a script, which has no offload threads
            return $fn instanceof OffloadTask ? $fn->run() : $fn(...$args);
        }
        if (!$fn instanceof OffloadTask && !is_callable($fn)) {
            throw new \InvalidArgumentException('offload() needs an OffloadTask, a function name or [Class::class, "staticMethod"]');
        }
        $out = unserialize(Scheduler::instance()->jobs->run(serialize([$fn, $args])));
        if (!($out['ok'] ?? false)) {
            throw new OffloadException(($out['class'] ?? 'Error') . ': ' . ($out['message'] ?? 'offloaded job failed'));
        }
        return $out['value'];
    }

    /**
     * An offloaded job threw, and the message names the original exception
     * class; or the offload thread stopped before the job was done.
     */
    final class OffloadException extends \RuntimeException
    {
    }
}

namespace Cairo\Internal {

    use Cairo\Context;
    use Cairo\OffloadException;

    /**
     * The offload() jobs that fibers of one request thread wait for. A job
     * goes straight into the inbox of an offload thread and its result comes
     * straight back into this thread's (cairo_offload_send() and
     * cairo_offload_done() in offload.c); Go has no part in it.
     */
    final class Jobs
    {
        /** @var array<int, Waiter> job id => the fiber that waits for its result */
        private array $waiting = [];

        public function __construct(private readonly Waits $waits)
        {
        }

        /**
         * Send $job, a serialized [$fn, $args], to an offload thread and
         * suspend the current fiber until its serialized result is here. In
         * a program the offload threads start with its servers: until then
         * a job runs in place, and ends as it would on one of them.
         * Throws when the fiber's context ends first: the job then runs on,
         * and its result finds nobody.
         */
        public function run(string $job): string
        {
            $ctx = Context::current();
            if ($ctx->requestId === 0) {
                throw new \LogicException('Cairo I/O must run inside a request handler or an async() task');
            }
            $ctx->throwIfDone();
            while (($id = \cairo_offload_send($job, $ctx->requestId)) === 0) {
                $this->waits->sleep(0.001);   // every offload thread has a full queue
            }
            if ($id < 0) {
                $answer = OffloadWorker::answer($job);   // a program that has no servers, or none yet
                $ctx->throwIfDone();
                return $answer;
            }
            $this->waiting[$id] = $waiter = new Waiter();
            try {
                $ended = $this->waits->park($ctx, -1.0, $waiter, Waits::OFFLOAD);
            } finally {
                unset($this->waiting[$id]);
            }
            if ($waiter->error !== null) {
                throw $waiter->error;
            }
            if (!$waiter->done) {
                throw Waits::exceptionOf($ctx, (string) $ended);
            }
            return (string) $waiter->result[1];
        }

        /**
         * The loop took an 'offloaded' event: the result of job `id`, or the
         * `error` that it has none. A job whose fiber no longer waits, or
         * that a thread before this one sent, is not found.
         *
         * @param array{id: int, result?: string, error?: string} $event
         */
        public function done(array $event): void
        {
            $waiter = $this->waiting[$event['id']] ?? null;
            if (isset($event['error'])) {
                $waiter?->fail(new OffloadException($event['error']));
            } else {
                $waiter?->wake(0, $event['result'], true);
            }
        }
    }

    /** Runs Cairo\offload() jobs, one at a time, on an offload thread. */
    final class OffloadWorker
    {
        /** @var list<\Closure(self): void> what onStart() was given */
        private static array $starters = [];
        /** @var list<\Closure(): void> what beforeJob() was given */
        private array $beforeJob = [];
        /** @var list<\Closure(): void> what afterJob() was given */
        private array $afterJob = [];
        private static ?self $current = null;

        /** @internal The worker of this thread, when it is an offload thread that has come to its jobs. */
        public static function current(): ?self
        {
            return self::$current;
        }

        /**
         * @internal Calls $start with the worker of each offload thread
         * that starts, once the thread has run server.php and before its
         * first job (as Scheduler::onStart() does on a request thread).
         *
         * @param \Closure(self): void $start
         */
        public static function onStart(\Closure $start): void
        {
            self::$starters[] = $start;
        }

        /**
         * @internal Calls $before before each job of this thread: a job
         * begins with nothing of what ran on the thread before it, as a
         * request does.
         *
         * @param \Closure(): void $before
         */
        public function beforeJob(\Closure $before): void
        {
            $this->beforeJob[] = $before;
        }

        /**
         * @internal Calls $after when each job of this thread has ended:
         * the thread's one PHP request runs the jobs of every request, and
         * what one of them left on the thread is not for the next.
         *
         * @param \Closure(): void $after
         */
        public function afterJob(\Closure $after): void
        {
            $this->afterJob[] = $after;
        }

        /**
         * The value of each registered static now (Cairo\RequestLocal), for
         * the jobs to begin with, as each request begins with it.
         *
         * @return list<array{\ReflectionProperty, mixed}>
         */
        private static function registeredValues(): array
        {
            if (!class_exists(\Cairo\RequestLocal::class, false)) {
                return [];
            }
            $values = [];
            foreach (\Cairo\RequestLocal::registered() as $name => $_) {
                [$class, $property] = explode('::$', $name, 2);
                $p = new \ReflectionProperty($class, $property);
                if ($p->isInitialized()) {
                    $values[] = [$p, $p->getValue()];
                }
            }
            return $values;
        }

        /** Runs $job, a serialized [$fn, $args], and returns how it ended, serialized. */
        public static function answer(string $job): string
        {
            try {
                [$fn, $args] = unserialize($job);
                return serialize(['ok' => true, 'value' => $fn instanceof \Cairo\OffloadTask ? $fn->run() : $fn(...$args)]);
            } catch (\Throwable $e) {
                return serialize(['ok' => false, 'class' => $e::class, 'message' => $e->getMessage()]);
            }
        }

        public function run(): void
        {
            self::$current = $this;
            foreach (self::$starters as $start) {
                $start($this);
            }
            // What a job begins with is what a request begins with: the
            // buffers and the values of the registered statics that the
            // thread had before its first job, once server.php has run.
            $level = ob_get_level();
            $statics = self::registeredValues();
            while (true) {
                // The job a thread waited for before it ran server.php comes first.
                $event = Runtime::$first ?? \cairo_next_event(true);   // null: woken for nothing
                Runtime::$first = null;
                $type = $event['type'] ?? null;
                if ($type === 'shutdown') {
                    return;
                }
                if ($type !== 'offload') {
                    continue;
                }
                if (ob_get_level() !== $level) {
                    \cairo_output_drop($level);
                }
                if ($statics !== []) {
                    foreach ($statics as [$p, $value]) {
                        $p->setValue(null, $value);   // an object is the same object, an array a copy
                    }
                }
                foreach ($this->beforeJob as $before) {
                    $before();
                }
                $out = self::answer($event['payload']);
                \cairo_locks_job_ended();   // a Cairo\Sync lock that the job left taken
                \cairo_offload_done($out);
                foreach ($this->afterJob as $after) {
                    $after();
                }
            }
        }
    }
}

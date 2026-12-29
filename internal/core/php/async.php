<?php
/**
 * async(), await() and all(): the fibers a request starts next to its
 * own. And sleep(), the wait that suspends only the fiber.
 */

declare(strict_types=1);

namespace Cairo {

    use Cairo\Internal\Scheduler;

    /** A unit of concurrent work started with async(). */
    final class Task
    {
        /** @internal */ public bool $done = false;
        /** @internal */ public mixed $result = null;
        /** @internal */ public ?\Throwable $error = null;
        /** @internal @var list<\Fiber> */ public array $waiters = [];
        /** @internal @var (callable(): mixed)|null what the task runs, until it has */ public mixed $job = null;
        /** @internal the context its fiber is bound to, until it ends */ public ?Context $context = null;

        /**
         * @internal What the task's fiber runs. The task is the fiber's job
         * itself: a closure around $job was about a tenth of a task's cost.
         */
        public function run(): void
        {
            $job = $this->job;
            $context = $this->context;
            $this->job = $this->context = null;
            try {
                $this->result = \cairo_guard($job, true);   // exit() is no result
            } catch (\Throwable $e) {
                $this->error = $e;
                Scheduler::instance()->taskFailed();
            } finally {
                $context->finish();
            }
            $this->done = true;
            foreach ($this->waiters as $waiter) {
                Scheduler::instance()->ready($waiter);
            }
            $this->waiters = [];
        }
    }

    /**
     * Run $fn concurrently in its own fiber, under the current context.
     * It runs until its first suspension, then async() returns. Where no
     * scheduler runs (an offload() job, a shutdown function of a script), $fn
     * runs to its end before async() returns.
     */
    function async(callable $fn): Task
    {
        return Internal\spawnTask(Context::current(), $fn);
    }

    /** Wait for a task; rethrows its exception. */
    function await(Task $task): mixed
    {
        if (!$task->done) {
            $fiber = \Fiber::getCurrent();
            if ($fiber !== null) {
                $task->waiters[] = $fiber;
                \cairo_suspend($task);
                if (!$task->done) {
                    throw new Context\Deadlock();   // the tasks of the request wait for one another (deadlock.php)
                }
            } elseif (Scheduler::onStack()) {
                Scheduler::instance()->drive(static fn (): bool => $task->done);
            } else {
                throw new \LogicException('await() must be called inside a request');
            }
        }
        if ($task->error !== null) {
            throw $task->error;
        }
        return $task->result;
    }

    /**
     * A task that finishes when all $tasks finish, with their results in the
     * same order (keys kept).
     * @param array<Task> $tasks
     */
    function all(array $tasks): Task
    {
        return async(static function () use ($tasks): array {
            $results = [];
            foreach ($tasks as $key => $task) {
                $results[$key] = await($task);
            }
            return $results;
        });
    }

    /**
     * Sleep without blocking the thread: the fiber suspends, and the thread
     * runs other fibers until the time is up. Throws
     * Context\DeadlineExceeded or Context\Canceled if the request's context
     * ends first.
     */
    function sleep(float $seconds): void
    {
        if (\cairo_sleep($seconds)) {
            return;   // a fiber of a request: parked from C (under.c)
        }
        if (\Fiber::getCurrent() === null) {
            if (Scheduler::onStack()) {
                await(async(static fn () => sleep($seconds)));
            } elseif ($seconds > 0) {
                // The thread sleeps: a script with no scheduler, server.php
                // as it starts, an offload() job. For as long as a wait in a
                // fiber counts, thirty years (Waits::park()), in whole
                // seconds and the rest: usleep() counts microseconds in 32
                // bits, 71 minutes, and no number of them is INF.
                $seconds = min($seconds, 1e9);
                $whole = (int) $seconds;
                time_nanosleep($whole, (int) (($seconds - $whole) * 1e9));
            }
            return;
        }
        Scheduler::instance()->waits->sleep($seconds);
    }

    /**
     * Keeps the calling fiber's turn until it next waits: its time slice
     * does not end before (App::timeSlice()), so no other request of the
     * thread runs between here and that wait. For the few statements that
     * read and then write something the thread's requests share (a static,
     * an object that outlives the request) and count on running together:
     *
     *     Cairo\keepTurn();
     *     if (!isset(self::$clients[$key])) {
     *         self::$clients[$key] = new Client($key);
     *     }
     *
     * Any wait ends it (a query, a sleep(), an await()). Code that goes on
     * to compute for long holds its thread until then, as all code did
     * before time slices.
     */
    function keepTurn(): void
    {
        \cairo_keep_turn();
    }
}

namespace Cairo\Internal {

    use Cairo\Context;

/** @internal async(), with the parent context given: start $fn in a new fiber. */
    function spawnTask(Context $parent, callable $fn): \Cairo\Task
    {
        $task = new \Cairo\Task();
        if (!Scheduler::running()) {
            // Nothing here could resume a fiber that waits: the task runs
            // in place, as offload() does off the request threads.
            try {
                $task->result = $fn();
            } catch (\Throwable $e) {
                $task->error = $e;
            }
            $task->done = true;
            return $task;
        }
        $task->job = $fn;
        $task->context = $parent->child();
        Scheduler::instance()->startFiber($task, $task->context);
        return $task;
    }
}

<?php
/**
 * go(): a task of the running request, as Go's go statement starts a
 * goroutine. What it returns goes on a channel, and Sync\WaitGroup and
 * Sync\Group wait for tasks.
 */

declare(strict_types=1);

namespace Cairo {

    /**
     * Start $fn(...$args) as a task: it runs in a fiber of its own on this
     * thread, under a child of the current context, until its first wait,
     * and then go() returns. Nothing is returned, as in Go: a task sends
     * its result on a Channel, and code waits for tasks with a
     * Sync\WaitGroup or a Sync\Group.
     *
     *     $prices = new Channel(count($ids));
     *     $wg = new WaitGroup();
     *     foreach ($ids as $id) {
     *         $wg->go(fn () => $prices->send([$id, fetchPrice($id)]));
     *     }
     *     $wg->wait();
     *
     * A task belongs to its request: when the request ends, what the task
     * waits for is canceled. An error that the code expects is caught in
     * the task and sent on the channel. An exception that leaves the task
     * is written to the log and ends the request's context: the wait that
     * the request is in (a channel, a WaitGroup, a query) and every later
     * one throws Context\TaskFailed, whose getPrevious() is the exception.
     * A handler can catch it and still answer; uncaught, it is a 500. A
     * task that ends with its own context (canceled, past its deadline)
     * has not failed. Under Context::withoutCancel() the context that ends
     * is that one, and not the request's; and the failure of a task that
     * still runs after its request was answered is only logged.
     *
     * Where no scheduler runs (an offload() job, a shutdown function of a
     * script), $fn runs to its end before go() returns, and what it throws
     * leaves go().
     */
    function go(callable $fn, mixed ...$args): void
    {
        Internal\Spawned::start(Context::current(), $fn, $args, null);
    }
}

namespace Cairo\Internal {

    use Cairo\Context;

    /** @internal Who starts tasks and is told of each one's end: a Sync\WaitGroup, a Sync\Group. */
    interface Joined
    {
        /**
         * A task that this one started let $error out. True: the exception
         * is this one's to keep, and ends no request.
         */
        public function taskFailed(\Throwable $error): bool;

        /** A task that this one started has ended, after taskFailed() where it failed. */
        public function taskEnded(): void;
    }

    /**
     * @internal A task of go(): the job of its fiber itself
     * (Scheduler::startFiber()), with no handle that anybody waits on.
     */
    final class Spawned
    {
        // Plain properties with a default, written one by one and only where
        // they differ: a constructor that promotes five readonly ones was a
        // twentieth of what a task costs, and so is the first write of a
        // typed property that has no value yet.
        /** @var callable what the task runs */
        private mixed $fn = null;
        /** @var array<int|string, mixed> */
        private array $args = [];
        private ?Context $context = null;
        /** Who is told when the task has ended: the group that started it. */
        private ?Joined $group = null;

        /**
         * Starts $fn(...$args) under a child of $parent.
         *
         * @param array<int|string, mixed> $args
         */
        public static function start(Context $parent, callable $fn, array $args, ?Joined $group): void
        {
            if (Scheduler::running()) {
                $task = new self();
                $task->fn = $fn;
                $task->context = $context = $parent->child();
                if ($args !== []) {
                    $task->args = $args;
                }
                if ($group !== null) {
                    $task->group = $group;
                }
                Scheduler::instance()->startFiber($task, $context);
                return;
            }
            // Nothing here could resume a fiber that waits: the task runs in
            // place, as offload() does off the request threads.
            try {
                $fn(...$args);
            } catch (\Throwable $e) {
                if ($group === null || !$group->taskFailed($e)) {
                    throw $e;
                }
            } finally {
                $group?->taskEnded();
            }
        }

        /** What the task's fiber runs. */
        public function run(): void
        {
            $fn = $this->fn;
            $args = $this->args;
            $error = null;
            try {
                // The guard turns the unwind of a task that was stopped at
                // its deadline into an exception: what follows always runs.
                \cairo_guard($args === [] ? $fn : static fn (): mixed => $fn(...$args));
            } catch (\Throwable $e) {
                $error = $e;
            }
            $this->context->finish();
            $group = $this->group;
            // The request is told before the group: the fiber that waits for
            // the group is woken by the failure, not by the count.
            if ($error !== null && ($group === null || !$group->taskFailed($error))) {
                $this->failed($error);
            }
            try {
                $group?->taskEnded();
            } catch (\Throwable $e) {
                // The count of a WaitGroup that the task had counted down
                // itself. Nothing is above this fiber to catch it, and it
                // is the mistake of the request's code: its failure.
                if (!$group->taskFailed($e)) {
                    $this->failed($e);
                }
            }
        }

        /** The task let $e out and nobody takes it: the log has it, and the task's request ends with it. */
        private function failed(\Throwable $e): void
        {
            Scheduler::instance()->taskFailed();
            $context = $this->context;
            if ($e instanceof Context\ContextException && $context->endedAs() !== null) {
                return;   // the task ended with its context, as its wait told it
            }
            $at = '';
            if ($this->fn instanceof \Closure) {
                $fn = new \ReflectionFunction($this->fn);
                $at = ' (' . ($fn->isInternal() ? $fn->getName() : $fn->getFileName() . ':' . $fn->getStartLine()) . ')';
            }
            \cairo_log('cairo: a task of go() failed' . $at . ': ' . $e);
            $context->fail($e);
            if ($context->requestId === Main::$id) {
                \cairo_main_cancel();
            }
        }
    }
}

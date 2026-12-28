<?php
/**
 * How a context ends for what happened inside its request: a task failed, or
 * its tasks all wait for one another. A part of Cairo\Context, in a file of
 * its own.
 */

declare(strict_types=1);

namespace Cairo {

    /** @internal how Cairo\Context ends from inside its request, which uses this */
    trait ContextEnd
    {
        private ?\Throwable $cause = null;   // what left a task of go() and ended this context

        /**
         * @internal A task under this context let $cause out (tasks.php): the
         * context whose end is the task's ends, the request's own or the one
         * of withoutCancel() above the task, and each wait under that one
         * throws Context\TaskFailed. False where it has ended or been answered.
         */
        public function fail(\Throwable $cause): bool
        {
            $ctx = $this->top();
            if ($ctx->ended !== null || $ctx->finished || $ctx->answered) {
                return false;
            }
            $ctx->cause = $cause;
            $ctx->endHere('task_failed');
            return true;
        }

        /**
         * @internal Nothing can wake what waits under this context any more
         * (deadlock.php): the context that fail() ends does so here, and each
         * wait under it throws Context\Deadlock.
         */
        public function deadlocked(): void
        {
            $ctx = $this->top();
            if ($ctx->ended === null) {
                $ctx->endHere('deadlock');
            }
        }

        /** The context whose end is the end of all that runs under this one: the request's own, or that of withoutCancel(). */
        private function top(): self
        {
            for ($ctx = $this; !$ctx->detached && $ctx->parent !== null;) {
                $ctx = $ctx->parent;
            }
            return $ctx;
        }

        private function endHere(string $why): void
        {
            $this->ended = $why;
            if (!$this->detached && !$this->answered) {
                Internal\Scheduler::instance()->failedRequests[$this->requestId] = true;   // Go asks no scope of it
            }
            $this->wake();
        }

        /** @internal The exception of this context, which ended as $ended: what a wait under it throws. */
        public function errorOf(string $ended): Context\ContextException
        {
            if ($ended === 'task_failed') {
                for ($ctx = $this; $ctx->cause === null && $ctx->parent !== null; $ctx = $ctx->parent) {
                }
                return new Context\TaskFailed($ctx->cause);
            }
            return match ($ended) {
                'canceled' => new Context\Canceled(),
                'deadlock' => new Context\Deadlock(),
                default => new Context\DeadlineExceeded(),
            };
        }
    }
}

namespace Cairo\Internal {

    /**
     * What the thread's loop calls when nothing can wake a request
     * (deadlock.c), outside every request: a function, and here, where it is
     * loaded, because a class that is not loaded yet is asked of the app's
     * class loaders first, and what one of those throws would end the thread.
     *
     * @internal
     * @param list<\Fiber> $fibers
     * @param list<\Cairo\Context> $contexts
     * @param list<\Cairo\Task> $tasks
     */
    function deadlock(array $fibers, array $contexts, array $tasks): void
    {
        Runtime::loadOnUse('deadlock.php');
        Deadlock::end($fibers, $contexts, $tasks);
    }
}

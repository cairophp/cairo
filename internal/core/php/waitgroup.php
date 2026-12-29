<?php
/**
 * Cairo\Sync\WaitGroup and Cairo\Sync\Group: waiting for the tasks of
 * go(), as Go's sync.WaitGroup and errgroup.Group do.
 */

declare(strict_types=1);

namespace Cairo\Sync {

    use Cairo\Channel;
    use Cairo\Context;
    use Cairo\Internal\Spawned;

    /**
     * Waits for a set of tasks, as Go's sync.WaitGroup: go() starts a task
     * that the group counts, and wait() returns when every counted task
     * has ended. The tasks' results travel on a Channel.
     *
     *     $wg = new WaitGroup();
     *     foreach ($urls as $url) {
     *         $wg->go(fn () => $pages->send(fetch($url)));
     *     }
     *     $wg->wait();
     *
     * A group belongs to the PHP thread that made it, as its tasks do.
     */
    final class WaitGroup implements \Cairo\Internal\Joined
    {
        private int $count = 0;
        /** What wait() receives from, once a fiber had to wait. */
        private ?Channel $zero = null;
        /** A task of the group let an exception out: wait() asks its context also when no task is left. */
        private bool $failed = false;

        /**
         * Start $fn(...$args) as a task that the group counts: add(1),
         * Cairo\go() and done() when the task has ended, however it ended.
         */
        public function go(callable $fn, mixed ...$args): void
        {
            $this->count++;
            Spawned::start(Context::current(), $fn, $args, $this);
        }

        /** Count $n more tasks, for a task that calls done() itself. Call it before the task starts. */
        public function add(int $n = 1): void
        {
            if ($this->count + $n < 0) {
                throw new \LogicException('negative WaitGroup counter');
            }
            $this->count += $n;
            if ($this->count === 0 && $this->zero !== null) {
                while ($this->zero->trySend(true)) {
                    // each fiber that waits takes one
                }
            }
        }

        /** One counted task has ended. */
        public function done(): void
        {
            $this->add(-1);
        }

        /**
         * Wait until every counted task has ended. Only the fiber waits.
         * Throws Context\DeadlineExceeded, Context\Canceled or
         * Context\TaskFailed when the current context ends first, and
         * after a task of the group failed also when no task is left to
         * wait for.
         */
        public function wait(): void
        {
            if ($this->count !== 0) {
                ($this->zero ??= new Channel())->recv();
            } elseif (!$this->failed) {
                return;
            }
            // The end of a context wakes its tasks as well, and the last of
            // them to go reports the count as reached: it was not.
            Context::current()->throwIfDone();
        }

        /** @internal A task of go() let an exception out: it is its request's. */
        public function taskFailed(\Throwable $error): bool
        {
            $this->failed = true;
            return false;
        }

        /** @internal A task of go() has ended. */
        public function taskEnded(): void
        {
            $this->add(-1);
        }
    }

    /**
     * Tasks that succeed or fail together, as Go's errgroup.Group: the
     * first exception that leaves one of its tasks cancels the others, and
     * wait() throws it. The group takes the exceptions of its tasks: they
     * end the group and not the request, so code that wants to go on after
     * a failure runs its tasks in a group.
     *
     *     $g = new Group();
     *     $g->go(fn () => $users->send(loadUsers()));
     *     $g->go(fn () => $orders->send(loadOrders()));
     *     $g->wait();   // throws what the first failed task threw
     *
     * Its tasks run under a context of the group's (context()), derived
     * from the one that was current when the group was made. A group
     * belongs to the PHP thread that made it.
     */
    final class Group implements \Cairo\Internal\Joined
    {
        private readonly Context $context;
        private int $running = 0;
        private ?\Throwable $error = null;
        /** What wait() receives from, once a fiber had to wait. */
        private ?Channel $zero = null;
        /** A place for each task that may run at a time (limit()). */
        private ?Channel $places = null;

        public function __construct()
        {
            $this->context = Context::current()->withCancel();
        }

        /** The context the group's tasks run under: canceled at the first failure, and when wait() returns. */
        public function context(): Context
        {
            return $this->context;
        }

        /** At most $n tasks of the group run at a time: go() waits for a place. Call it before the first go(). */
        public function limit(int $n): static
        {
            if ($n < 1) {
                throw new \ValueError('Group::limit() needs at least 1');
            }
            if ($this->running !== 0) {
                throw new \LogicException('Group::limit() must be called before the group starts a task');
            }
            $this->places = new Channel($n);
            return $this;
        }

        /**
         * Start $fn(...$args) as a task of the group, under the group's
         * context. With a limit, waits for a place first, and throws when
         * the current context ends before there is one.
         */
        public function go(callable $fn, mixed ...$args): void
        {
            $this->places?->send(true);
            $this->running++;
            Spawned::start($this->context, $fn, $args, $this);
        }

        /**
         * Wait until every task of the group has ended, then cancel the
         * group's context. Throws the first exception that left a task.
         * Only the fiber waits; throws the current context's exception
         * when that ends first.
         */
        public function wait(): void
        {
            $waited = $this->running !== 0;
            if ($waited) {
                ($this->zero ??= new Channel())->recv();
            }
            $this->context->cancel();
            if ($this->error !== null) {
                throw $this->error;
            }
            if ($waited) {
                Context::current()->throwIfDone();  // as in WaitGroup::wait()
            }
        }

        /** @internal A task of go() let an exception out: the first one is the group's, and cancels the others. */
        public function taskFailed(\Throwable $error): bool
        {
            if ($this->error === null) {
                $this->error = $error;
                $this->context->cancel();
            }
            return true;
        }

        /** @internal A task of go() has ended. */
        public function taskEnded(): void
        {
            $this->places?->tryRecv();
            if (--$this->running === 0 && $this->zero !== null) {
                while ($this->zero->trySend(true)) {
                    // each fiber that waits takes one
                }
            }
        }
    }
}

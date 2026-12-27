<?php
/**
 * Cairo\Sync\Mutex, Semaphore, Once and Cond: how the tasks of one PHP
 * thread keep one another out and wake one another, as Go's sync package
 * has them.
 */

declare(strict_types=1);

namespace Cairo\Sync {

    use Cairo\Internal\CondWait;

    /**
     * A lock between the tasks of one PHP thread, as Go's sync.Mutex: one
     * task has it at a time, and lock() waits for it, in the order the
     * tasks came. Waiting suspends only the fiber, and ends with the
     * context it waits under (Context\DeadlineExceeded or Context\Canceled
     * is thrown, and the lock is not taken):
     * `$ctx->withTimeout(0.2)->run(fn () => $mutex->lock())` gives up
     * after 0.2 s.
     *
     *     $mutex->with(function () use ($cache, $key) {
     *         $cache[$key] ??= load($key);   // load() waits: no other task loads the key meanwhile
     *     });
     *
     * Tasks take turns only where they wait, so a lock is for a section
     * that waits (a query, a call) or that a time slice can end.
     *
     * A lock is the task's that took it until it is unlocked, by that task
     * or by any other, as in Go. A request that is stopped at its deadline
     * runs no `finally`: with() unlocks then too, and a task that ends
     * with a lock it took has it unlocked for it, with a line in the log.
     * The same task locking twice waits for itself.
     *
     * A mutex belongs to the PHP thread that made it: each thread of a
     * server has its own. It can be neither cloned nor serialized.
     *
     * @method void lock() Take the lock: waits while another task has it.
     * @method bool tryLock() Take the lock if it is free and nobody waits for it: false otherwise, without waiting.
     * @method void unlock() Give the lock back; the task that waited longest has it next. Throws \LogicException when it is not locked.
     * @method mixed with(callable $fn) Call $fn with the lock taken and return what it returns; the lock goes back however $fn ended.
     */
    final class Mutex extends \Cairo\Internal\MutexCore
    {
    }

    /**
     * A counting semaphore between the tasks of one PHP thread, as Go's
     * semaphore.Weighted: $permits tasks at a time, for a limit on what
     * runs together.
     *
     *     $limit = new Semaphore(8);
     *     foreach ($urls as $url) {
     *         $wg->go(fn () => $limit->with(fn () => fetch($url)));   // 8 fetches at a time
     *     }
     *
     * acquire() waits in the order the tasks came: one that asks for
     * several permits is not passed over by those behind it that ask for
     * fewer. Waiting suspends only the fiber and ends with its context, as
     * a Mutex's does. Permits are the task's that took them until they are
     * released, by that task, by one it started, or by any other; a task
     * that ends with permits has them released for it, with a line in the
     * log.
     *
     * A semaphore belongs to the PHP thread that made it. It can be
     * neither cloned nor serialized.
     *
     * @method void acquire(int $permits = 1) Take $permits: waits until that many are free and nobody waits ahead.
     * @method bool tryAcquire(int $permits = 1) Take $permits if they are free and nobody waits: false otherwise, without waiting.
     * @method void release(int $permits = 1) Give $permits back. Throws \LogicException for more than are held.
     * @method mixed with(callable $fn, int $permits = 1) Call $fn with $permits taken and return what it returns; they go back however $fn ended.
     * @method int available() How many permits are free now.
     */
    final class Semaphore extends \Cairo\Internal\SemaphoreCore
    {
        /** @param int $permits how many tasks hold one at a time, 1 or more */
        public function __construct(int $permits)
        {
            parent::__construct($permits);
        }
    }

    /**
     * Runs a function once, as Go's sync.Once: the first do() calls its
     * function, and every do() that comes while it runs waits for it and
     * calls nothing.
     *
     *     $this->warm->do(fn () => $this->table = loadTable());
     *
     * As in Go, a function that throws has run: its exception leaves that
     * do(), and later calls do nothing. Only a function that its request's
     * deadline stopped has not run, and the next do() calls its own.
     *
     * Once for the PHP thread that made it: each thread of a server has
     * its own.
     */
    final class Once
    {
        private bool $done = false;
        private readonly Mutex $running;

        public function __construct()
        {
            $this->running = new Mutex();
        }

        /** Call $fn unless a do() of this Once has run its function already; waits for one that is running. */
        public function do(callable $fn): void
        {
            if ($this->done) {
                return;
            }
            $this->running->with(function () use ($fn): void {
                if ($this->done) {
                    return;
                }
                try {
                    $fn();
                } finally {
                    $this->done = true;
                }
            });
        }
    }

    /**
     * A condition that tasks wait for, as Go's sync.Cond: wait() gives up
     * the mutex and suspends the fiber until signal() or broadcast() wakes
     * it, then takes the mutex again. What it waits for is checked in a
     * loop, with the mutex held:
     *
     *     $cond->mutex->with(function () use ($cond, $queue) {
     *         while ($queue->isEmpty()) {
     *             $cond->wait();
     *         }
     *         return $queue->dequeue();
     *     });
     *
     * A Channel is the simpler tool for handing values over; a Cond is for
     * a state that several tasks watch.
     */
    final class Cond
    {
        /** @var array<int, \WeakReference<CondWait>> the waits, the longest first */
        private array $waits = [];
        private int $last = 0;

        public function __construct(public readonly Mutex $mutex = new Mutex())
        {
        }

        /**
         * Unlock the mutex, wait for signal() or broadcast(), and lock it
         * again. When the context ends first, its exception is thrown and
         * the mutex is NOT held: wait inside `$cond->mutex->with()`, which
         * unlocks only what is still locked.
         */
        public function wait(): void
        {
            $wait = new CondWait($this, ++$this->last);
            $this->waits[$this->last] = \WeakReference::create($wait);
            $this->mutex->unlock();
            $wait->woken->recv();
            $this->mutex->lock();
        }

        /** Wake the task that has waited longest, if any waits. */
        public function signal(): void
        {
            foreach ($this->waits as $id => $ref) {
                unset($this->waits[$id]);
                $wait = $ref->get();
                // A wait whose context has ended throws: the signal is the next one's.
                if ($wait !== null && $wait->context->endedAs() === null) {
                    $wait->woken->trySend(true);
                    return;
                }
            }
        }

        /** Wake every task that waits. */
        public function broadcast(): void
        {
            $waits = $this->waits;
            $this->waits = [];
            foreach ($waits as $ref) {
                $ref->get()?->woken->trySend(true);
            }
        }

        /** @internal a wait is over */
        public function forget(int $id): void
        {
            unset($this->waits[$id]);
        }
    }
}

namespace Cairo\Internal {

    use Cairo\Channel;
    use Cairo\Context;
    use Cairo\Sync\Cond;

    /**
     * @internal One wait of a Cond, which the frame of wait() holds: it
     * leaves its Cond's list with that frame, also when the frame is
     * unwound at a deadline, which runs no `finally` but every destructor.
     */
    final class CondWait
    {
        public readonly Channel $woken;
        public readonly Context $context;

        public function __construct(private readonly Cond $cond, private readonly int $id)
        {
            $this->woken = new Channel(1);
            $this->context = Context::current();
        }

        public function __destruct()
        {
            $this->cond->forget($this->id);
        }
    }

    /**
     * @internal The wait for a lock where no fiber of a request runs
     * (sync_semaphore.c): on the thread's own stack, where a classic request
     * runs, a task takes the permits while the scheduler runs, and hands
     * them to nobody, because the stack's code has no task that ends
     * before its PHP request does. Anywhere else nothing runs that could
     * release them.
     */
    function lockElsewhere(MutexCore|SemaphoreCore $lock, int $permits): void
    {
        if (!Scheduler::onStack()) {
            throw new \LogicException('the lock is taken, and waiting for a Cairo\Sync lock must happen inside a request handler or a task');
        }
        \Cairo\await(\Cairo\async(static function () use ($lock, $permits): void {
            $lock instanceof MutexCore ? $lock->lock() : $lock->acquire($permits);
            $lock->disown($permits);
        }));
    }
}

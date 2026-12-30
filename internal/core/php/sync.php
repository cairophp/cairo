<?php
/**
 * Cairo\Sync\Mutex, Semaphore and Cond (Once is in once.php): how the tasks of one PHP
 * thread keep one another out and wake one another, as Go's sync package
 * has them, and by a name (named()) the tasks of every thread.
 */

declare(strict_types=1);

namespace Cairo\Sync {

    use Cairo\Internal\CondWait;
    use Cairo\Internal\SharedLocks;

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
     * A mutex made with `new` belongs to the PHP thread that made it: each
     * thread of a server has its own. One asked for by a name is the same
     * for every thread (named()). It can be neither cloned nor serialized.
     *
     * @method void lock() Take the lock: waits while another task has it.
     * @method bool tryLock() Take the lock if it is free and nobody waits for it: false otherwise, without waiting.
     * @method void unlock() Give the lock back; the task that waited longest has it next. Throws \LogicException when it is not locked.
     * @method mixed with(callable $fn) Call $fn with the lock taken and return what it returns; the lock goes back however $fn ended.
     */
    final class Mutex extends \Cairo\Internal\MutexCore
    {
        /** @var array<string, self> the thread's own objects of the shared ones, by name */
        private static array $named = [];

        /**
         * The mutex that every PHP thread of the server shares under
         * $name: one task of one thread has it at a time.
         *
         *     Mutex::named('rebuild')->with(fn () => rebuildIndex());
         *
         * It is a Mutex in every way but three. The thread that locked it
         * unlocks it: any task of that thread may, and an unlock on
         * another thread throws \LogicException. What a request still
         * holds when it is over, by a fatal error too, is unlocked for
         * it. And the order is strict among the waits of one thread only:
         * a lock that is unlocked is free for whoever comes first, until
         * a thread has waited for about a millisecond, which is then the
         * next to have it.
         *
         * A server has at most 1,024 named mutexes unless
         * App::sharedLimits() names another number (\OverflowException),
         * under names of 1 to 255 bytes (\LengthException).
         */
        public static function named(string $name): self
        {
            if (!isset(self::$named[$name])) {
                $kept = \cairo_kept($name);
                self::$named[$kept] = \Cairo\Internal\Main::named(SharedLocks::share(new self(), SharedLocks::MUTEX, $kept, 1), [self::class, 'named'], $kept);
            }
            return self::$named[$name];
        }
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
     * A semaphore made with `new` belongs to the PHP thread that made it.
     * One asked for by a name is the same for every thread (named()). It
     * can be neither cloned nor serialized.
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

        /** @var array<string, array{self, int}> the thread's own objects of the shared ones and their permits, by name */
        private static array $named = [];

        /**
         * The semaphore that every PHP thread of the server shares under
         * $name: $permits tasks at a time on all threads together, for a
         * limit of the whole server.
         *
         *     Semaphore::named('exports', 2)->with(fn () => export($id));   // two exports at a time
         *
         * The first thread to ask for a name sets its permits, and another
         * number for it is a \LogicException. Permits are released on the
         * thread that took them, as a named Mutex is unlocked
         * (Mutex::named() has the rest).
         */
        public static function named(string $name, int $permits): self
        {
            [$lock, $has] = self::$named[$name] ?? [null, 0];
            if ($lock === null) {
                $kept = \cairo_kept($name);
                $lock = SharedLocks::share(new self($permits), SharedLocks::SEMAPHORE, $kept, $permits);
                self::$named[$kept] = [$lock, $permits];
                \Cairo\Internal\Main::named($lock, [self::class, 'named'], $kept, $permits);
            } elseif ($has !== $permits) {
                throw new \LogicException("the shared semaphore '$name' has $has permits, and was asked for with $permits");
            }
            return $lock;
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
            if ($mutex->isShared()) {
                throw new \LogicException('a Cond wakes the tasks of its own thread: its mutex cannot be one that the threads share by a name');
            }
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
            $wait->signaled = false;
        }

        /** Wake the task that has waited longest, if any waits. */
        public function signal(): void
        {
            foreach ($this->waits as $id => $ref) {
                unset($this->waits[$id]);
                $wait = $ref->get();
                // A wait whose context has ended throws: the signal is the next one's.
                if ($wait !== null && $wait->context->endedAs() === null) {
                    $wait->signaled = true;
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
     * A signal that came to a wait which then ended without the mutex (its
     * context ended while another task held that) is handed to the next.
     */
    final class CondWait
    {
        /** signal() woke this one, and it does not have the mutex yet. */
        public bool $signaled = false;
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
            if ($this->signaled) {
                $this->cond->signal();
            }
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

    /**
     * @internal The locks that the threads share by a name
     * (Mutex::named(), Semaphore::named(), the lock of a Once::named()):
     * Go has their permits and the line of those that wait
     * (shared_lock.go), and sync_semaphore.c whose of the thread's tasks
     * they are.
     */
    final class SharedLocks
    {
        /** The kinds of shared lock, each with names of its own. Keep in sync with shared_lock.go. */
        public const MUTEX = 0;
        public const SEMAPHORE = 1;
        public const ONCE = 2;

        /** A Once's steps of cairo_shared() (shared_lock.go). */
        public const ONCE_LOAD = 32;
        public const ONCE_STORE = 33;
        public const ONCE_DONE = 34;

        /** Go's number of the lock of $kind that the threads share under $name. */
        public static function number(int $kind, string $name, int $permits): int
        {
            $made = Go::callNow('sync.lock.named', ['name' => $name, 'kind' => $kind, 'permits' => $permits]);
            if (\is_array($made) && isset($made['permits'])) {
                throw new \LogicException("the shared semaphore '$name' has {$made['permits']} permits, and was asked for with $permits");
            }
            return Shared::done($made);
        }

        /**
         * $lock, which is new, as the one that the threads share under $name.
         *
         * @template T of MutexCore|SemaphoreCore
         * @param T $lock
         * @return T
         */
        public static function share(MutexCore|SemaphoreCore $lock, int $kind, string $name, int $permits): MutexCore|SemaphoreCore
        {
            $lock->share($kind, self::number($kind, $name, $permits));
            return $lock;
        }
    }

    /**
     * @internal The wait for $permits of a shared lock that are not free
     * (sync_semaphore.c): a Go operation, so in a request only the fiber
     * waits, under its context, and elsewhere the thread does. Only
     * where no fiber of a request can wait on the thread itself: a
     * classic request's own stack, an offload thread.
     */
    function sharedLock(int $kind, int $id, int $permits, int $holder): void
    {
        if (Go::call('sync.lock.acquire', ['kind' => $kind, 'id' => $id, 'n' => $permits, 'holder' => $holder]) !== true) {
            throw new \LogicException('the request that asked for the shared lock is over');
        }
    }
}

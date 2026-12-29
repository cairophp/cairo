<?php

// Cairo\Pool: a per-thread pool of connections. Loaded by runtime.php's
// autoloader on first use.

declare(strict_types=1);

namespace Cairo {

    use Cairo\Internal\PoolEntry;
    use Cairo\Internal\PoolWaiter;
    use Cairo\Internal\Scheduler;
    use Cairo\Internal\Waiter;

    /** Cairo\Pool had no free connection within its acquire timeout. */
    final class PoolTimeout extends \RuntimeException
    {
    }

    /**
     * A per-thread pool of connections (PDO, Redis clients, sockets), so each
     * fiber gets its own connection: a connection must never be used by two
     * fibers at once.
     *
     *     $db = new Pool(fn () => new PDO($dsn, $user, $pass), max: 10);
     *     $pdo = $db->get();                        // this fiber's, until it ends
     *     $db->with(fn (PDO $pdo) => $pdo->query('SELECT 1'));   // only for the callback
     *
     * Make a pool where the servers are made: every PHP thread has a pool of
     * its own, with its own $max connections. When all connections are in
     * use, get() suspends the fiber until one is returned, or until its
     * request ends: at its deadline, or when it is cancelled (a
     * Cairo\Context\ContextException). With $acquireTimeout the wait also
     * ends after that many seconds (a PoolTimeout).
     *
     * A connection is reset before the next fiber gets it: a PDO
     * transaction left open is rolled back; pass $reset to do more, such as
     * `fn (PDO $pdo) => $pdo->exec('DISCARD ALL')`. A connection whose reset
     * throws, or leaves a transaction open, is dropped. $maxLifetime and
     * $maxIdleTime (seconds, 0: no limit) retire connections before the
     * server or a firewall cuts them. An age is counted by the time of day
     * and by the clock that nobody sets, and the older of the two counts:
     * the first is off by what the system's clock was set by meanwhile, and
     * the second leaves out the time a machine was suspended.
     */
    #[\Cairo\Internal\Copied(except: ['idle', 'open', 'waiters'])]
    final class Pool
    {
        /** @var list<PoolEntry> */
        private array $idle = [];
        private int $open = 0;
        /** @var \WeakMap<Context, ?PoolEntry> a fiber's own context => its connection (null: it gave it back, and release() is deferred there once) */
        private \WeakMap $held;
        /** @var \WeakMap<Context, true> the contexts whose end gives their connection back: asked of $held, one that gave it back (null) would defer again */
        private \WeakMap $releases;
        /** @var array<int, PoolWaiter> fibers waiting for a connection, oldest first */
        private array $waiters = [];
        /** @var \Closure(): mixed */
        private \Closure $factory;
        /** @var (\Closure(mixed): void)|null */
        private ?\Closure $reset;
        private bool $ages;

        /** @param (callable(mixed): void)|null $reset */
        public function __construct(
            callable $factory,
            private readonly int $max = 16,
            private readonly ?float $acquireTimeout = null,
            private readonly float $maxLifetime = 0,
            private readonly float $maxIdleTime = 0,
            ?callable $reset = null,
        ) {
            if ($max < 1) {
                throw new \InvalidArgumentException('a pool needs max >= 1');
            }
            foreach ([$acquireTimeout ?? 0.0, $maxLifetime, $maxIdleTime] as $seconds) {
                // NAN is below nothing, and get() would take it for no limit: asked by name.
                if ($seconds < 0 || is_nan($seconds)) {
                    throw new \InvalidArgumentException('a pool\'s timeouts and lifetimes cannot be negative or NAN');
                }
            }
            $this->factory = \Closure::fromCallable($factory);
            $this->reset = $reset === null ? null : \Closure::fromCallable($reset);
            $this->ages = $maxLifetime > 0 || $maxIdleTime > 0;
            $this->held = new \WeakMap();
            $this->releases = new \WeakMap();
        }

        /**
         * The current fiber's connection: the same one on every call in this
         * fiber, returned to the pool when the fiber ends (dropped if the
         * request was cancelled; call discard() after a connection error). A
         * child task from async() gets its own. Under Context::run() it is
         * the fiber's as well, and stays so after: but once a context that
         * was current there has ended (a withTimeout() that ran out), what
         * the connection was in the middle of is unknown, so it is dropped
         * and the next get() opens another.
         */
        public function get(): mixed
        {
            // Not current(): nothing ends a context that run() made current.
            $own = Context::own();
            $entry = $this->held[$own] ?? null;
            if ($entry !== null && $entry->cut === $own->cut()) {
                return $entry->conn;
            }
            if ($entry !== null) {
                $this->held[$own] = null;
                $this->drop($entry);
            }
            $taken = $this->acquire();
            $taken->cut = $own->cut();
            if (!isset($this->releases[$own])) {
                $this->releases[$own] = true;
                // Weak, so that a context nobody finished (its code was
                // unwound) is freed, and its connection's place with it.
                $ref = \WeakReference::create($own);
                Context::defer(function () use ($ref): void {
                    if (($own = $ref->get()) !== null) {
                        $this->release($own);
                    }
                });
            }
            $this->held[$own] = $taken;
            return $taken->conn;
        }

        /**
         * Borrow a connection for $fn only, then return it. When $fn throws,
         * or the request was cancelled meanwhile, the connection is dropped
         * instead: it may have been cut off in the middle of a reply.
         */
        public function with(callable $fn): mixed
        {
            $own = Context::own();
            $cut = $own->cut();
            $entry = $this->acquire();
            // No finally: when $fn throws or is unwound at the deadline,
            // $entry goes with this frame and its destructor drops it.
            $result = $fn($entry->conn);
            if (Context::current()->err() === null && $own->cut() === $cut) {
                $this->giveBack($entry);
            } else {
                $this->drop($entry);
            }
            return $result;
        }

        /** Give the current fiber's connection back before the fiber ends. */
        public function put(): void
        {
            // Under a context of run() that has ended (its deadline, a
            // cancel), a wait on the connection may have been cut off.
            $this->release(Context::own(), Context::current()->err() !== null);
        }

        /** Drop the current fiber's connection (it broke); the pool may open a new one. */
        public function discard(): void
        {
            $own = Context::own();
            if (($entry = $this->held[$own] ?? null) !== null) {
                $this->held[$own] = null;
                $this->drop($entry);
            }
        }

        /** @return array{open: int, idle: int, waiting: int, max: int} */
        public function stats(): array
        {
            return ['open' => $this->open, 'idle' => count($this->idle), 'waiting' => count($this->waiters), 'max' => $this->max];
        }

        private function acquire(): PoolEntry
        {
            $now = $this->ages ? microtime(true) : 0.0;
            $tick = $this->ages ? hrtime(true) : 0;
            while (($entry = array_pop($this->idle)) !== null) {
                if (!$this->ages || !$this->expired($entry, $now, $tick)) {
                    $entry->from = $this;
                    return $entry;
                }
                $this->open--;
            }
            if ($this->open < $this->max) {
                $this->open++;
                $entry = new PoolEntry($this, $now, $tick);
            } elseif (($entry = $this->wait())->made) {
                return $entry;
            }
            // $entry is counted already: a factory that throws, or is
            // unwound at the deadline, takes it along, and its place is free.
            $entry->conn = ($this->factory)();
            $entry->made = true;
            return $entry;
        }

        /**
         * Wait for a returned connection, or for the place of one that was
         * dropped, whose entry has none yet.
         *
         * The fiber parks on its thread under its context, so the wait ends
         * with the request (its deadline, a client that left) whether the
         * pool has something for it or not: a request that keeps a connection
         * while a task of its own waits for one gets none back, ever. With an
         * acquireTimeout the wait ends after that time as well.
         */
        private function wait(): PoolEntry
        {
            $ctx = Context::current();
            $fiber = \Fiber::getCurrent();
            if ($fiber === null || $ctx->requestId === 0 || !Scheduler::running()) {
                if (Scheduler::onStack()) {
                    return \Cairo\await(\Cairo\async(fn (): PoolEntry => $this->wait()));
                }
                throw new \LogicException('the pool is exhausted and there is no request fiber to wait in');
            }
            $waiter = new PoolWaiter($ctx, new Waiter());
            $id = spl_object_id($waiter);
            $this->waiters[$id] = $waiter;
            try {
                $ended = Scheduler::instance()->waits->park($ctx, $this->acquireTimeout ?? -1.0, $waiter->park, Internal\Waits::PARKED);
            } finally {
                unset($this->waiters[$id]);
            }
            if ($waiter->entry !== null) {
                return $waiter->entry;
            }
            if ($ended !== null) {
                $ctx->ended($ended);
            }
            if (($err = $ctx->err()) !== null) {
                throw $err;
            }
            throw new PoolTimeout(sprintf(
                'no connection became free in %.3g s: all %d are in use and %d more requests are waiting',
                $this->acquireTimeout,
                $this->max,
                count($this->waiters),
            ));
        }

        /** Whether $entry is too old at the time of day $now, which is $tick on the clock that nobody sets. */
        private function expired(PoolEntry $entry, float $now, int $tick): bool
        {
            $age = max($now - $entry->opened, ($tick - $entry->openedTick) / 1e9);
            $idle = max($now - $entry->idleSince, ($tick - $entry->idleTick) / 1e9);
            return ($this->maxLifetime > 0 && $age >= $this->maxLifetime)
                || ($this->maxIdleTime > 0 && $idle >= $this->maxIdleTime);
        }

        private function release(Context $own, bool $ended = false): void
        {
            if (($entry = $this->held[$own] ?? null) === null) {
                return;
            }
            $this->held[$own] = null;
            if ($ended || $own->err() !== null || $entry->cut !== $own->cut()) {
                // Cancelled or past its deadline: an I/O wait on the
                // connection may have been cut off, so it is not reused.
                $this->drop($entry);
                return;
            }
            $this->giveBack($entry);
        }

        private function giveBack(PoolEntry $entry): void
        {
            $conn = $entry->conn;
            try {
                // Before the reset, which does more and not less: a
                // transaction left open would be the next fiber's.
                if ($conn instanceof \PDO && $conn->inTransaction()) {
                    $conn->rollBack();
                }
                // And one that was ended with SQL, which nobody saw end, is
                // not its request's to roll back once the next fiber has it.
                if ($conn instanceof \PDO && class_exists(Internal\Transactions::class, false)) {
                    Internal\Transactions::ended($conn);
                }
                if ($this->reset !== null) {
                    ($this->reset)($conn);
                    if ($conn instanceof \PDO && $conn->inTransaction()) {
                        throw new \LogicException('it left a transaction open');
                    }
                }
            } catch (\Throwable $e) {
                \cairo_log('cairo: pool: dropped a connection whose reset failed: ' . $e->getMessage());
                $this->drop($entry);
                return;
            }
            if ($this->ages) {
                $entry->idleSince = microtime(true);
                $entry->idleTick = hrtime(true);
                if ($this->expired($entry, $entry->idleSince, $entry->idleTick)) {
                    $this->drop($entry);
                    return;
                }
            }
            \cairo_race_handed_on($conn);
            if (($waiter = $this->nextWaiter()) !== null) {
                $waiter->entry = $entry;   // still out: lost with a waiter that never runs again
                $waiter->wake();
                return;
            }
            $entry->from = null;
            $this->idle[] = $entry;
        }

        private function drop(PoolEntry $entry): void
        {
            $entry->from = null;
            $this->lost();
        }

        /**
         * @internal A connection that was out is gone (PoolEntry's
         * destructor, for one that nothing gave back): the longest waiting
         * fiber opens a new one. The place is handed to it, as a connection
         * is: counted as free until that fiber runs, it went to whoever
         * asked first, and the one that had waited the longest waited again,
         * behind all the others.
         */
        public function lost(): void
        {
            if (($waiter = $this->nextWaiter()) === null) {
                $this->open--;
                return;
            }
            $waiter->entry = new PoolEntry($this, $this->ages ? microtime(true) : 0.0, $this->ages ? hrtime(true) : 0);
            $waiter->wake();
        }

        /** The longest waiting fiber whose request is still alive. */
        private function nextWaiter(): ?PoolWaiter
        {
            foreach ($this->waiters as $id => $waiter) {
                unset($this->waiters[$id]);
                if ($waiter->ctx->err() === null) {
                    return $waiter;
                }
                $waiter->wake();   // past its deadline: it wakes with nothing and throws
            }
            return null;
        }
    }
}

namespace Cairo\Internal {

    use Cairo\Context;
    use Cairo\Pool;

    /**
     * One connection of a Cairo\Pool. While it is out (a fiber has it, or
     * is being handed it), $from is its pool, and whatever frees this
     * object without giving it back (a frame that an exception or the stop
     * at the deadline unwound, a context that nobody finished) frees its
     * place in the pool: a destructor runs where a finally does not.
     */
    final class PoolEntry
    {
        public mixed $conn = null;
        /** Whether it was opened: until then the entry only has a place in the pool. */
        public bool $made = false;
        public float $idleSince;
        public int $idleTick;
        /** Context::cut() of the fiber that has it, when it took it. */
        public int $cut = 0;

        /** @param float $opened the time of day it was opened at, and $openedTick the same in hrtime() nanoseconds */
        public function __construct(public ?Pool $from, public readonly float $opened, public readonly int $openedTick)
        {
            $this->idleSince = $opened;
            $this->idleTick = $openedTick;
        }

        public function __destruct()
        {
            $this->from?->lost();
        }
    }

    /** A fiber waiting for one of a Cairo\Pool's connections. */
    final class PoolWaiter
    {
        /** The connection it was handed, or the place of one that was dropped. */
        public ?PoolEntry $entry = null;

        public function __construct(public readonly Context $ctx, public readonly Waiter $park)
        {
        }

        public function wake(): void
        {
            $this->park->wake(0, null, true);
        }
    }
}

<?php
/**
 * Cairo\Sync\Once: a function that runs once, for a thread or, by a name,
 * for the whole server.
 */

declare(strict_types=1);

namespace Cairo\Sync {

    use Cairo\Internal\Shared;
    use Cairo\Internal\SharedLocks;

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
     * value() is do() for a function whose result is wanted: the first
     * call computes it, and every call returns it.
     *
     *     $rates = $this->rates->value(fn () => fetchRates());
     *
     * A Once made with `new` is once for the PHP thread that made it: each
     * thread of a server has its own. One asked for by a name is once for
     * the server (named()).
     */
    final class Once
    {
        private bool $done = false;
        private mixed $value = null;
        private readonly Mutex $running;
        /** Go's number of the Once that the threads share, or -1 for the thread's own. */
        private int $shared = -1;

        /** @var array<string, self> the thread's own objects of the shared ones, by name */
        private static array $named = [];

        public function __construct()
        {
            $this->running = new Mutex();
        }

        /**
         * The Once that every PHP thread of the server shares under
         * $name: its function runs once for the whole server, on the first
         * thread that comes, and the tasks of every thread wait for it
         * meanwhile.
         *
         *     Once::named('migrate')->do(fn () => migrate());
         *
         * What value() returns crosses to the other threads as a copy: a
         * scalar as it is, anything else through serialize(), so it must
         * be a value that can be serialized, and it counts against the
         * limits of shared values (App::sharedLimits()). It lives as long
         * as the process: a reload of the code keeps it.
         */
        public static function named(string $name): self
        {
            if (!isset(self::$named[$name])) {
                $once = new self();
                $once->shared = SharedLocks::number(SharedLocks::ONCE, $name, 1);
                $once->running->share(SharedLocks::ONCE, $once->shared);
                self::$named[$name] = $once;
                \Cairo\Internal\Main::named($once, [self::class, 'named'], $name);
            }
            return self::$named[$name];
        }

        /** Call $fn unless a do() of this Once has run its function already; waits for one that is running. */
        public function do(callable $fn): void
        {
            if ($this->done) {
                return;
            }
            $this->running->with(function () use ($fn): void {
                if ($this->done || $this->ranElsewhere()) {
                    return;
                }
                try {
                    $fn();
                } finally {
                    if ($this->shared >= 0) {
                        \cairo_shared(SharedLocks::ONCE_DONE, $this->shared);
                    }
                    $this->done = true;
                }
            });
        }

        /**
         * What $fn returns, computed once: the first value() calls $fn and
         * keeps its result, and every later one returns that result and
         * calls nothing; one that comes while $fn runs waits for it.
         *
         * A function that throws has NOT run here: its exception leaves
         * that value(), and the next call tries its own function. After a
         * do(), value() returns null.
         */
        public function value(callable $fn): mixed
        {
            if ($this->done) {
                return $this->value;
            }
            return $this->running->with(function () use ($fn): mixed {
                if (!$this->done && !$this->ranElsewhere()) {
                    $value = $fn();
                    if ($this->shared >= 0) {
                        \cairo_shared(SharedLocks::ONCE_STORE, $this->shared, null, Shared::pack($value));
                    }
                    $this->value = $value;
                    $this->done = true;
                }
                return $this->value;
            });
        }

        /** Whether another thread ran the function of this shared Once: what it returned is this thread's from then on. */
        private function ranElsewhere(): bool
        {
            if ($this->shared < 0) {
                return false;
            }
            $ran = \cairo_shared(SharedLocks::ONCE_LOAD, $this->shared);
            if ($ran === null) {
                return false;
            }
            $this->value = Shared::unpack($ran[0]);
            return $this->done = true;
        }
    }
}

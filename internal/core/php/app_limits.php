<?php
/**
 * The limits of an app's declaration: how much a request thread holds and
 * serves before it is replaced, what a request does while none has room
 * for it, and for how long one request has a thread before the others of
 * that thread get their turn. A part of Cairo\App, in a file of its own.
 */

declare(strict_types=1);

namespace Cairo {

    /** @internal declare the limits on Cairo\App, which uses this */
    trait AppLimits
    {
        private int $maxInFlight = 0;
        private int $maxRunning = 0;
        private int $maxRequests = 0;
        private int $maxMemory = 0;
        private ?int $maxTotalMemory = null;
        private float $newestFirstAfter = 0.1;
        private float $maxQueueWait = 0.0;
        private float $timeSlice = 0.005;
        /** @var array{names: int, value: int, memory: int} sharedLimits(); 0 is Cairo's own */
        private array $sharedLimits = ['names' => 0, 'value' => 0, 'memory' => 0];

        /**
         * Backpressure: at most $requests requests in flight per request
         * thread (0, the default, means no cap). Further requests wait in
         * Go, which costs a goroutine, not PHP memory, until one finishes or
         * their context ends. Use it when each request holds a lot of
         * memory.
         */
        public function maxInFlight(int $requests): static
        {
            $this->own(__FUNCTION__);
            if ($requests < 0) {
                throw new \InvalidArgumentException('maxInFlight must be 0 or more');
            }
            $this->maxInFlight = $requests;
            return $this;
        }

        /**
         * Isolated mode with more threads than CPUs: at most $threads
         * request threads run a request at a time (0, the default: all of
         * them). A thread that waits with its request (a database, an HTTP
         * call, a sleep) gives its place to a request that waits for one,
         * so an app can have the many threads that its waits want without
         * having them all compute at once, which is what makes the slowest
         * requests slower. Give it about the number of CPUs. A thread that
         * wakes goes on at once, whatever runs then: $threads bounds the
         * requests that begin, not the ones that come back from a wait. A
         * call that waits where Cairo does not see it (an extension that is
         * not on the non-blocking list) keeps its place meanwhile. No
         * effect in fiber mode, and none in classic mode, where PHP's own
         * waits hold their thread.
         */
        public function maxRunning(int $threads): static
        {
            $this->own(__FUNCTION__);
            if ($threads < 0) {
                throw new \InvalidArgumentException('maxRunning must be 0 or more');
            }
            $this->maxRunning = $threads;
            return $this;
        }

        /**
         * Overload: which request goes next while more of them wait than the
         * server can run. Requests wait for a PHP thread in isolated and
         * classic mode, and for a place of maxInFlight() in fiber mode, and
         * the one that has waited longest goes first. Once that one has
         * waited $seconds (0.1 by default), the newest goes first instead,
         * until the oldest is younger again: under overload the oldest is the
         * one closest to its client's own timeout, and a server that serves
         * them in order answers nobody in time. Every fourth turn stays the
         * oldest's, for the clients that wait for their answer, unless
         * requests leave the queue because their clients gave up. 0 keeps the
         * order of arrival.
         */
        public function newestFirstAfter(float $seconds): static
        {
            $this->own(__FUNCTION__);
            $this->newestFirstAfter = self::wait('newestFirstAfter', $seconds);
            return $this;
        }

        /**
         * Overload: a request that has waited $seconds for a PHP thread
         * (isolated and classic mode) or for a place of maxInFlight() is not
         * run. Its client gets a 503 with Retry-After, a gRPC call
         * UNAVAILABLE, right then. 0, the default, lets it wait until its
         * deadline, or until its client leaves.
         */
        public function maxQueueWait(float $seconds): static
        {
            $this->own(__FUNCTION__);
            $this->maxQueueWait = self::wait('maxQueueWait', $seconds);
            return $this;
        }

        private static function wait(string $setting, float $seconds): float
        {
            if (!($seconds >= 0 && $seconds <= 86400)) {
                throw new \InvalidArgumentException("$setting must be between 0 and 86400 seconds");
            }
            return $seconds;
        }

        /**
         * Replace a request thread with a fresh one after it has served $n
         * requests (0, the default, never). The old thread finishes the
         * requests it holds first, so none fail. Use it to bound slow leaks.
         */
        public function maxRequests(int $n): static
        {
            $this->own(__FUNCTION__);
            if ($n < 0) {
                throw new \InvalidArgumentException('maxRequests must be 0 or more');
            }
            $this->maxRequests = $n;
            return $this;
        }

        /**
         * Replace a request thread with a fresh one once, after a request, its
         * PHP memory use (memory_get_usage()) is at least $limit: bytes, or a
         * string such as '256M' (0, the default, never).
         */
        public function maxMemory(int|string $limit): static
        {
            $this->own(__FUNCTION__);
            $bytes = is_int($limit) ? $limit : self::bytes($limit);
            if ($bytes < 0) {
                throw new \InvalidArgumentException('maxMemory must be 0 or more');
            }
            $this->maxMemory = $bytes;
            return $this;
        }

        /**
         * Fiber mode: how much memory the PHP threads may have together
         * before requests wait: bytes, or a string such as '1G' (0: they
         * never wait). The default is three quarters of the container's
         * memory, or of the machine's. Past it a thread that has requests
         * under way begins the next one once one of them has ended.
         */
        public function maxTotalMemory(int|string $limit): static
        {
            $this->own(__FUNCTION__);
            $bytes = is_int($limit) ? $limit : self::bytes($limit);
            if ($bytes < 0) {
                throw new \InvalidArgumentException('maxTotalMemory must be 0 or more');
            }
            $this->maxTotalMemory = $bytes;
            return $this;
        }

        private static function bytes(string $size): int
        {
            if (!preg_match('/^\s*(\d+)\s*([KMG]?)B?\s*$/i', $size, $m)) {
                throw new \InvalidArgumentException("invalid memory size '$size'; use bytes or a number with K, M or G");
            }
            $bytes = (int) $m[1] * match (strtoupper($m[2])) {
                'K' => 1024,
                'M' => 1024 ** 2,
                'G' => 1024 ** 3,
                default => 1,
            };
            if (!is_int($bytes)) {
                throw new \InvalidArgumentException("the memory size '$size' is more than a number of bytes can be");
            }
            return $bytes;
        }

        /**
         * Time slices, in fiber mode: a request whose code has computed for
         * $seconds without waiting (0.005 by default, 0.001 at least; a
         * thread that waits for its CPU or sits in one call does not count
         * as computing) gives way to the other requests of that thread, and
         * goes on once they have had their turn, after $seconds at the
         * latest. From then on, until it waits, its slices are a quarter
         * of $seconds (0.001 at least): it has shown that it computes.
         * Without them a request that computes for a second keeps every
         * request that shares its thread waiting for that second. The code
         * is not told: it goes on where it was, as after a wait. It gives
         * way only where nothing but its own PHP code is under way, so not
         * inside the comparison of a usort(), an autoloader, __get() or a
         * file that include_once is running, not inside one long call of a
         * C function, and not while an error handler that it set since its
         * last wait is on; a slice that is over inside __get() or another
         * call that PHP made by itself ends once that has returned (from
         * PHP 8.4). Code that reads and then writes what the
         * thread's requests share, and counts on no other request running
         * in between, keeps its turn with Cairo\keepTurn(). 0 turns them
         * off: a request then has its thread until it waits or ends.
         * `cairo serve --time-slice` overrides it.
         */
        public function timeSlice(float $seconds): static
        {
            $this->own(__FUNCTION__);
            if ($seconds != 0 && !($seconds >= 0.001 && $seconds <= 60)) {
                throw new \InvalidArgumentException('timeSlice must be 0, or between 0.001 and 60 seconds');
            }
            $this->timeSlice = $seconds;
            return $this;
        }

        /** @internal What timeSlice() set, in seconds. */
        public function slice(): float
        {
            return $this->timeSlice;
        }

        /**
         * The limits of what the PHP threads share by a name
         * (Cairo\Sync\Atomic, Cairo\Sync\Map). It is memory outside PHP's
         * memory_limit, so it is bounded, and a call that would pass a
         * limit throws: $names of each kind (1,024 unless set, 65,536 at
         * most; \OverflowException), $value bytes for one value with its
         * key (1 MiB unless set, 1 KiB to 1 GiB; \LengthException) and
         * $memory bytes for all values together (64 MiB unless set, 1 MiB
         * at least; \OverflowException). A size is bytes, or a string
         * such as '256M'. Call it before the first value is shared: the
         * limits are the process's, set once, and a reload that names
         * others is another declaration.
         *
         *     $app->sharedLimits(memory: '256M');
         */
        public function sharedLimits(?int $names = null, int|string|null $value = null, int|string|null $memory = null): static
        {
            $this->own(__FUNCTION__);
            $limits = ['names' => $names ?? 0, 'value' => self::size($value), 'memory' => self::size($memory)];
            if ($names !== null && ($names < 1 || $names > 65536)) {
                throw new \InvalidArgumentException('sharedLimits: names must be between 1 and 65536');
            }
            if ($value !== null && ($limits['value'] < 1024 || $limits['value'] > 1024 ** 3)) {
                throw new \InvalidArgumentException('sharedLimits: value must be between 1K and 1G');
            }
            if ($memory !== null && $limits['memory'] < 1024 ** 2) {
                throw new \InvalidArgumentException('sharedLimits: memory must be 1M or more');
            }
            $this->sharedLimits = $limits;
            Internal\Go::callNow('sync.limits', $limits);
            return $this;
        }

        private static function size(int|string|null $size): int
        {
            return \is_string($size) ? self::bytes($size) : $size ?? 0;
        }

        /** @return array{int, int} maxRequests and maxMemory in bytes; 0 means no limit */
        public function recycleLimits(): array
        {
            return [$this->maxRequests, $this->maxMemory];
        }
    }
}

<?php
/**
 * The limits of an app's declaration: how much a request thread holds and
 * serves before it is replaced. A part of Cairo\App, in a file of its own.
 */

declare(strict_types=1);

namespace Cairo {

    /** @internal declare the limits on Cairo\App, which uses this */
    trait AppLimits
    {
        private int $maxInFlight = 0;
        private int $maxRequests = 0;
        private int $maxMemory = 0;

        /**
         * Backpressure: at most $n requests in flight per request thread (0,
         * the default, means no cap). Further requests wait in Go, which costs
         * a goroutine, not PHP memory, until one finishes or their context
         * ends. Use it when each request holds a lot of memory.
         */
        public function maxInFlight(int $n): static
        {
            if ($n < 0) {
                throw new \InvalidArgumentException('maxInFlight must be 0 or more');
            }
            $this->maxInFlight = $n;
            return $this;
        }

        /**
         * Replace a request thread with a fresh one after it has served $n
         * requests (0, the default, never). The old thread finishes the
         * requests it holds first, so none fail. Use it to bound slow leaks.
         */
        public function maxRequests(int $n): static
        {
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
            $bytes = is_int($limit) ? $limit : self::bytes($limit);
            if ($bytes < 0) {
                throw new \InvalidArgumentException('maxMemory must be 0 or more');
            }
            $this->maxMemory = $bytes;
            return $this;
        }

        private static function bytes(string $size): int
        {
            if (!preg_match('/^\s*(\d+)\s*([KMG]?)B?\s*$/i', $size, $m)) {
                throw new \InvalidArgumentException("invalid memory size '$size'; use bytes or a number with K, M or G");
            }
            return (int) $m[1] * match (strtoupper($m[2])) {
                'K' => 1024,
                'M' => 1024 ** 2,
                'G' => 1024 ** 3,
                default => 1,
            };
        }

        /** @return array{int, int} maxRequests and maxMemory in bytes; 0 means no limit */
        public function recycleLimits(): array
        {
            return [$this->maxRequests, $this->maxMemory];
        }
    }
}

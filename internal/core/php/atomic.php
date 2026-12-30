<?php
/**
 * Cairo\Sync\Atomic: a number or a flag that every PHP thread of a server
 * shares, by a name. It lives in Go (internal/core/shared_atomic.go).
 */

declare(strict_types=1);

namespace Cairo\Sync {

    use Cairo\Internal\Go;
    use Cairo\Internal\Shared;

    /**
     * An integer, a float or a bool that every PHP thread of the server reads
     * and writes, as Go's atomic.Int64 and atomic.Bool: a counter, a flag, a
     * number that must not lose an update. The same name is the same value on
     * every thread, and each call is one step: no other thread's call happens
     * in the middle of it.
     *
     *     $hits = Atomic::named('hits');
     *     $http->get('/', fn () => Response::text('visit ' . $hits->add(1)));
     *
     *     $open = Atomic::named('checkout.open', true);
     *     if (!$open->load()) { ... }
     *
     * What it holds is decided by the value it was first asked for with: an
     * int (and with none), a float or a bool, and it takes and gives that
     * type from then on (a float also takes an int).
     *
     * It lives as long as the process does: a reload of the code keeps its
     * value, and a restart begins again. No call waits. A server has at most
     * 1,024 of them unless App::sharedLimits() names another number
     * (\OverflowException), under names of 1 to 255 bytes (\LengthException).
     *
     * @template T of int|float|bool
     */
    final class Atomic
    {
        // The steps of cairo_atomic() (goAtomic in shared_atomic.go), which
        // take what the atomic holds in the bits above them.
        private const LOAD = 0;
        private const STORE = 1;
        private const ADD = 2;
        private const SWAP = 3;
        private const COMPARE_AND_SWAP = 4;

        /** What an atomic holds, as Go numbers it. */
        private const HOLDS = ['an int', 'a float', 'a bool'];

        /** @var array<string, self<int|float|bool>> the thread's own, by name */
        private static array $named = [];

        /** @param int $holds what it holds, as a step's high bits */
        private function __construct(private readonly int $id, private readonly int $holds)
        {
        }

        /**
         * The value called $name. The first thread to ask for a name makes
         * it, with $initial as its value (0 with none); after that $initial
         * only says what the caller takes it to hold, and a value of another
         * type than it holds is a \LogicException.
         *
         * @template V of int|float|bool
         * @param V|null $initial
         * @return self<V>
         */
        public static function named(string $name, int|float|bool|null $initial = null): self
        {
            $found = self::$named[$name] ?? null;
            if ($found === null) {
                [$id, $holds] = Shared::done(Go::callNow('sync.atomic.named', [
                    'name' => $name,
                    'kind' => self::kindOf($initial),
                    'int' => \is_float($initial) ? 0 : (int) $initial,
                    'float' => \is_float($initial) ? $initial : 0.0,
                ]));
                $kept = \cairo_kept($name);
                $found = self::$named[$kept] = new self($id, $holds << 4);
                \Cairo\Internal\Main::named($found, [self::class, 'named'], $kept);
            }
            if ($initial !== null && self::kindOf($initial) << 4 !== $found->holds) {
                throw new \LogicException("the shared Atomic '$name' holds " . self::HOLDS[$found->holds >> 4] . ', and was asked for with ' . self::HOLDS[self::kindOf($initial)]);
            }
            return $found;
        }

        private static function kindOf(int|float|bool|null $value): int
        {
            return \is_float($value) ? 1 : (\is_bool($value) ? 2 : ($value === null ? -1 : 0));
        }

        /**
         * The value now.
         *
         * @return T
         */
        public function load(): int|float|bool
        {
            return \cairo_atomic(self::LOAD | $this->holds, $this->id);
        }

        /**
         * Set the value.
         *
         * @param T $value
         */
        public function store(int|float|bool $value): void
        {
            \cairo_atomic(self::STORE | $this->holds, $this->id, $value);
        }

        /**
         * Add $delta, which may be negative: the new value. An int past the
         * largest integer wraps around, as in Go. Not for a bool
         * (\LogicException).
         *
         * @param T $delta
         * @return T
         */
        public function add(int|float $delta): int|float
        {
            return \cairo_atomic(self::ADD | $this->holds, $this->id, $delta);
        }

        /**
         * Set the value: the one before.
         *
         * @param T $value
         * @return T
         */
        public function swap(int|float|bool $value): int|float|bool
        {
            return \cairo_atomic(self::SWAP | $this->holds, $this->id, $value);
        }

        /**
         * Set the value to $new if it is $old now: whether it was. A float is
         * compared as it is stored, bit for bit: 0.0 is not -0.0.
         *
         * @param T $old
         * @param T $new
         */
        public function compareAndSwap(int|float|bool $old, int|float|bool $new): bool
        {
            return \cairo_atomic(self::COMPARE_AND_SWAP | $this->holds, $this->id, $old, $new);
        }
    }
}

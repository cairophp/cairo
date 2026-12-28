<?php
/**
 * Cairo\Sync\Atomic and Cairo\Sync\Map: what every PHP thread of a server
 * shares, by a name. A PHP thread has its own memory, so the values live
 * in Go (internal/core/shared.go) and cross as copies.
 */

declare(strict_types=1);

namespace Cairo\Sync {

    use Cairo\Internal\Shared;

    /**
     * An integer that every PHP thread of the server reads and writes, as
     * Go's atomic.Int64: a counter, a flag, a number that must not lose an
     * update. The same name is the same integer on every thread, and each
     * call is one step: no other thread's call happens in the middle of it.
     *
     *     $hits = Atomic::named('hits');
     *     $http->get('/', fn () => Response::text('visit ' . $hits->add(1)));
     *
     * It lives as long as the process does: a reload of the code keeps its
     * value, and a restart begins again. No call waits. A server has at most
     * 1,024 of them unless App::sharedLimits() names another number
     * (\OverflowException), under names of 1 to 255 bytes (\LengthException).
     */
    final class Atomic
    {
        // The steps of cairo_atomic() (goAtomic in shared_atomic.go).
        private const LOAD = 0;
        private const STORE = 1;
        private const ADD = 2;
        private const SWAP = 3;
        private const COMPARE_AND_SWAP = 4;

        /** @var array<string, self> the thread's own, by name */
        private static array $named = [];

        private function __construct(private readonly int $id)
        {
        }

        /**
         * The integer called $name. The first thread to ask for a name
         * makes it, with $initial as its value; after that $initial is
         * not looked at.
         */
        public static function named(string $name, int $initial = 0): self
        {
            return self::$named[$name] ??= new self(Shared::named('sync.atomic.named', ['name' => $name, 'value' => $initial]));
        }

        /** The value now. */
        public function load(): int
        {
            return \cairo_atomic(self::LOAD, $this->id);
        }

        /** Set the value. */
        public function store(int $value): void
        {
            \cairo_atomic(self::STORE, $this->id, $value);
        }

        /** Add $delta, which may be negative: the new value. Past the largest integer it wraps around, as in Go. */
        public function add(int $delta): int
        {
            return \cairo_atomic(self::ADD, $this->id, $delta);
        }

        /** Set the value: the one before. */
        public function swap(int $value): int
        {
            return \cairo_atomic(self::SWAP, $this->id, $value);
        }

        /** Set the value to $new if it is $old now: whether it was. */
        public function compareAndSwap(int $old, int $new): bool
        {
            return \cairo_atomic(self::COMPARE_AND_SWAP, $this->id, $old, $new) === 1;
        }
    }

    /**
     * A map that every PHP thread of the server reads and writes, as Go's
     * sync.Map: a cache that one thread fills for all, a registry, what is
     * known of each user or key. The same name is the same map on every
     * thread, and each call is one step.
     *
     *     $rates = Map::named('rates');
     *     $rate = $rates->load('EUR') ?? $rates->loadOrStore('EUR', fetchRate('EUR'));
     *
     * A value is copied in and copied out: what load() returns is the
     * caller's own, and changing it changes nothing in the map until it is
     * stored again. To change a value by what it is now, without losing
     * another thread's change, use compareAndSwap() in a loop, or an Atomic
     * for a number. Anything PHP can serialize can be a value (a closure
     * and a resource cannot); an object comes out as a copy made by
     * unserialize(), so its class must be loadable on every thread. Two
     * values are the same, for compareAndSwap() and compareAndDelete(),
     * when they are of the same type and their copies are the same: 1 is
     * not 1.0 or '1', and an array is itself only with its keys in the
     * same order.
     *
     * A key is an int or a string, and the same key as it would be in a PHP
     * array: '5' is 5.
     *
     * The map lives as long as the process does, and nothing leaves it by
     * itself: delete what is no longer needed. It is memory outside PHP's
     * memory_limit, so it is bounded: a value with its key is at most 1 MiB
     * (\LengthException), everything the server shares is at most 64 MiB
     * (\OverflowException), and a server has at most 1,024 maps. Those are
     * the limits unless the app names others (App::sharedLimits(), or
     * `shared:` in cairo.yml). No call waits.
     */
    final class Map
    {
        // The steps of cairo_shared() (goShared in shared_map.go).
        private const LOAD = 0;
        private const STORE = 1;
        private const LOAD_OR_STORE = 2;
        private const DELETE = 3;
        private const COMPARE_AND_SWAP = 4;
        private const COMPARE_AND_DELETE = 5;
        private const ALL = 6;
        private const CLEAR = 7;
        private const COUNT = 8;

        /** @var array<string, self> the thread's own, by name */
        private static array $named = [];

        private function __construct(private readonly int $id)
        {
        }

        /** The map called $name: the first thread to ask for a name makes it. */
        public static function named(string $name): self
        {
            return self::$named[$name] ??= new self(Shared::named('sync.map.named', ['name' => $name]));
        }

        // A value crosses as it is when it is null or a scalar, and as
        // PHP's serialized text in a list otherwise, which no scalar is
        // (Go keeps the bytes and never reads them). What Go found comes
        // back as a list of the one value, and null for nothing. Each
        // method says so itself: a call of a helper for it was a tenth of
        // a load.

        /** The value of $key, or $default where the map has none. */
        public function load(int|string $key, mixed $default = null): mixed
        {
            $found = \cairo_shared(self::LOAD, $this->id, $key);
            if ($found === null) {
                return $default;
            }
            return \is_array($found[0]) ? \unserialize($found[0][0]) : $found[0];
        }

        /** Set the value of $key. */
        public function store(int|string $key, mixed $value): void
        {
            \cairo_shared(self::STORE, $this->id, $key, $value === null || \is_scalar($value) ? $value : [\serialize($value)]);
        }

        /**
         * The value of $key if the map has one, and otherwise $value, which
         * is then stored: of the threads that call this at once for a new
         * key, one stores and all get its value. $loaded says whether the
         * value was there.
         *
         * @param-out bool $loaded
         */
        public function loadOrStore(int|string $key, mixed $value, ?bool &$loaded = null): mixed
        {
            $found = \cairo_shared(self::LOAD_OR_STORE, $this->id, $key, Shared::pack($value));
            $loaded = $found !== null;
            return $loaded ? Shared::unpack($found[0]) : $value;
        }

        /** Take $key out: its value, or $default where the map had none. */
        public function loadAndDelete(int|string $key, mixed $default = null): mixed
        {
            $found = \cairo_shared(self::DELETE, $this->id, $key);
            return $found === null ? $default : Shared::unpack($found[0]);
        }

        /** Take $key out. */
        public function delete(int|string $key): void
        {
            \cairo_shared(self::DELETE, $this->id, $key);
        }

        /** Set the value of $key: the one before, or $default where the map had none. */
        public function swap(int|string $key, mixed $value, mixed $default = null): mixed
        {
            $found = \cairo_shared(self::STORE, $this->id, $key, Shared::pack($value));
            return $found === null ? $default : Shared::unpack($found[0]);
        }

        /** Set the value of $key to $new if it is $old now: whether it was. A key with no value is never swapped. */
        public function compareAndSwap(int|string $key, mixed $old, mixed $new): bool
        {
            return \cairo_shared(self::COMPARE_AND_SWAP, $this->id, $key, Shared::pack($old), Shared::pack($new));
        }

        /** Take $key out if its value is $old now: whether it was. */
        public function compareAndDelete(int|string $key, mixed $old): bool
        {
            return \cairo_shared(self::COMPARE_AND_DELETE, $this->id, $key, Shared::pack($old));
        }

        /**
         * Call $each with every key and its value, until it returns false.
         * It walks a copy of the map taken when the call began, all of it
         * in this thread's memory: what other threads store meanwhile is
         * not in it.
         *
         * @param callable(int|string, mixed): mixed $each
         */
        public function range(callable $each): void
        {
            $all = \cairo_shared(self::ALL, $this->id);
            for ($i = 0, $n = \count($all); $i < $n; $i += 2) {
                if ($each($all[$i], Shared::unpack($all[$i + 1])) === false) {
                    return;
                }
            }
        }

        /** Take every key out. */
        public function clear(): void
        {
            \cairo_shared(self::CLEAR, $this->id);
        }

        /** How many keys the map has. */
        public function count(): int
        {
            return \cairo_shared(self::COUNT, $this->id);
        }
    }
}

namespace Cairo\Internal {

    /**
     * What the classes that threads share by a name have in common: the
     * number Go has for a name, the form a value crosses in, and the
     * exception for each of Go's limits.
     *
     * @internal
     */
    final class Shared
    {
        /**
         * The number of the object that $op makes or finds for a name.
         *
         * @param array<string, mixed> $payload
         */
        public static function named(string $op, array $payload): int
        {
            return self::done(Go::callNow($op, $payload));
        }

        /**
         * A value as it crosses: a scalar as it is, and anything else as
         * PHP's serialized text in a list, which no scalar is. Go keeps
         * the bytes and never reads them.
         */
        public static function pack(mixed $value): mixed
        {
            return $value === null || \is_scalar($value) ? $value : [\serialize($value)];
        }

        /** The value that pack() made $packed of. Only what this server's own threads packed comes here. */
        public static function unpack(mixed $packed): mixed
        {
            return \is_array($packed) ? \unserialize($packed[0]) : $packed;
        }

        /** $result, unless it says that a limit of names was in the way. */
        public static function done(mixed $result): mixed
        {
            if (\is_array($result) && isset($result['limit'])) {
                throw $result['limit'] === 'name'
                    ? new \LengthException('a shared name is 1 to 255 bytes')
                    : new \OverflowException('the server has as many shared names of this kind as it may (App::sharedLimits(), 1024 unless set)');
            }
            return $result;
        }
    }

    /**
     * @internal A Cairo\Channel that the threads share by a name
     * (Channel::named()). Its values and whoever waits for them are Go's
     * (shared_channel.go): a send or a receive that can go at once is one
     * call on this thread, and one that must wait is a Go operation, so
     * only its fiber waits, under its context.
     */
    final class SharedChannel
    {
        /** What channel.c asks sharedChannel() for: keep in sync with it. */
        public const RECV = 0;
        public const SEND = 1;
        public const POLL_RECV = 2;
        public const POLL_SEND = 3;
        public const SHUT = 4;
        public const IS_SHUT = 5;
        public const BUFFERED = 6;

        /** Go's steps on a channel (shared_channel.go). */
        public const TRY_RECV = 16;
        public const TRY_SEND = 17;
        public const CLOSE = 18;
        public const CLOSED = 19;
        public const COUNT = 20;

        /** The most places a shared channel may have. */
        private const MOST = 65536;

        /** The number of the channel that the threads share under $name. */
        public static function named(string $name, int $capacity): int
        {
            if ($capacity > self::MOST) {
                throw new \InvalidArgumentException('a shared channel has ' . self::MOST . ' places at most');
            }
            $made = Go::callNow('sync.chan.named', ['name' => $name, 'capacity' => $capacity]);
            if (\is_array($made) && isset($made['capacity'])) {
                throw new \LogicException("the shared channel '$name' has a capacity of {$made['capacity']}, and was asked for with $capacity");
            }
            return Shared::done($made);
        }

        /** Whether a send that waited went (false: the channel was closed), unless a limit was in its way. */
        public static function sent(mixed $result): bool
        {
            if (\is_array($result)) {
                throw ($result['limit'] ?? '') === 'value'
                    ? new \LengthException('the value is larger than a shared value may be (App::sharedLimits(), 1 MiB unless set)')
                    : new \OverflowException("the server's shared values are at their limit (App::sharedLimits(), 64 MiB unless set)");
            }
            return $result === true;
        }
    }

    /**
     * @internal One method of a Cairo\Channel that is shared by a name,
     * which channel.c calls: $what is the method, and what this returns is
     * what the method returns.
     */
    function sharedChannel(int $what, int $id, mixed $value = null): mixed
    {
        switch ($what) {
            case SharedChannel::RECV:
                $got = \cairo_shared(SharedChannel::TRY_RECV, $id) ?? Go::call('sync.chan.recv', ['id' => $id]);
                if ($got === false) {
                    throw new \Cairo\Channel\Closed();
                }
                return Shared::unpack($got[0]);
            case SharedChannel::SEND:
                $packed = Shared::pack($value);
                $sent = \cairo_shared(SharedChannel::TRY_SEND, $id, null, $packed)
                    ?? SharedChannel::sent(Go::call('sync.chan.send', ['id' => $id, 'value' => $packed]));
                if ($sent === false) {
                    throw new \Cairo\Channel\Closed();
                }
                return null;
            case SharedChannel::POLL_RECV:
                $got = \cairo_shared(SharedChannel::TRY_RECV, $id);
                if ($got === null) {
                    return [false];
                }
                return $got === false ? [true, null, false] : [true, Shared::unpack($got[0]), true];
            case SharedChannel::POLL_SEND:
                $sent = \cairo_shared(SharedChannel::TRY_SEND, $id, null, Shared::pack($value));
                if ($sent === false) {
                    throw new \Cairo\Channel\Closed();
                }
                return $sent === true;
            case SharedChannel::SHUT:
                \cairo_shared(SharedChannel::CLOSE, $id);
                return null;
            case SharedChannel::IS_SHUT:
                return \cairo_shared(SharedChannel::CLOSED, $id);
            case SharedChannel::BUFFERED:
                return \cairo_shared(SharedChannel::COUNT, $id);
        }
        throw new \LogicException('a shared channel has no such step');
    }
}

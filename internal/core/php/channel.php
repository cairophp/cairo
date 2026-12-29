<?php
/**
 * Cairo\Channel and select(): how the fibers of one PHP thread hand
 * values to one another and wait for one another.
 */

declare(strict_types=1);

namespace Cairo {

    /**
     * A channel between fibers, as in Go: of one PHP thread when it is made
     * with new, of every thread when it is asked for by a name (named()). send() waits
     * until a receiver takes the value (or, with a capacity, until there is
     * room), recv() waits for a value. Waiting suspends only the fiber, and
     * also ends when the request's context ends (Context\DeadlineExceeded or
     * Context\Canceled is thrown). After close(), receivers drain what is
     * buffered, then get Channel\Closed; send() throws Channel\Closed.
     *
     * Its values and the fibers that wait on it are kept in C, by the class
     * it extends (channel.c), which has send() and recv() themselves: a
     * channel can be neither cloned nor serialized.
     *
     * @method void send(mixed $value) Send $value: waits until a receiver takes it, or with a capacity until there is room. Throws Channel\Closed on a closed channel.
     * @method mixed recv() The next value: waits for one. Throws Channel\Closed once the channel is closed and drained.
     *
     * @implements \IteratorAggregate<int, mixed>
     */
    final class Channel extends Internal\ChannelCore implements \IteratorAggregate, \Countable
    {
        public function __construct(private readonly int $capacity = 0)
        {
            parent::__construct($capacity);
        }

        /**
         * The channel that every PHP thread of the server shares under
         * $name: what one thread sends, a fiber of any thread receives,
         * each value once. The same name is the same channel wherever it
         * is asked for, and the first to ask decides its capacity (another
         * capacity for a name that is there is a \LogicException).
         *
         * It is a Channel like any other, but for three things. A value
         * crosses as a copy: a scalar as it is, anything else through
         * serialize(), so a closure or a resource cannot be sent. It lives
         * as long as the server's process, with what is buffered in it,
         * and counts against the limits of App::sharedLimits(). And
         * select() takes none: receive from it in a task of its own.
         *
         * @param string $name 1 to 255 bytes
         * @param int $capacity 0 to 65536
         */
        public static function named(string $name, int $capacity = 0): self
        {
            $ch = new self($capacity);
            $ch->share(Internal\SharedChannel::named($name, $capacity));
            return Internal\Main::named($ch, [self::class, 'named'], $name, $capacity);
        }

        /** @internal the channel behind Context::done() */
        public static function forContext(Context $context): self
        {
            $ch = new self();
            $ch->ofContext($context);
            return $ch;
        }

        /** Like recv() without waiting: false when no value is ready. */
        public function tryRecv(mixed &$value = null): bool
        {
            $got = $this->pollRecv();
            if (!$got[0] || !$got[2]) {
                return false;
            }
            $value = $got[1];
            return true;
        }

        /** Like send() without waiting: false when the value cannot be taken now. */
        public function trySend(mixed $value): bool
        {
            return $this->pollSend($value);
        }

        public function close(): void
        {
            $this->shut();
        }

        public function isClosed(): bool
        {
            return $this->isShut();
        }

        /** Values buffered now. */
        public function count(): int
        {
            return $this->buffered();
        }

        public function capacity(): int
        {
            return $this->capacity;
        }

        /** Receives until the channel is closed and drained. */
        public function getIterator(): \Generator
        {
            while (true) {
                try {
                    $value = $this->recv();
                } catch (Channel\Closed) {
                    return;
                }
                yield $value;
            }
        }
    }

    /**
     * Wait on several channel operations and do the first one that can go,
     * as Go's select. Each case is a Channel (receive) or [Channel, value]
     * (send); keys name the cases. Returns [key, value, ok]: the received
     * value (null for a send), and ok false when a receive found the channel
     * closed (a context's done() channel included). When several cases are
     * ready, one is picked at random.
     *
     * $timeout in seconds: null waits as long as the context allows, 0 never
     * waits. When it passes, select() returns [null, null, false]. If the
     * context ends first and no case is ready, Context\DeadlineExceeded or
     * Context\Canceled is thrown; add `$ctx->done()` as a case to get it as
     * a case instead.
     *
     * @param array<int|string, Channel|array{Channel, mixed}> $cases
     * @return array{int|string|null, mixed, bool}
     */
    function select(array $cases, ?float $timeout = null): array
    {
        // C checks the cases, does the first that can go now and waits as a
        // fiber of a request waits (select.c). Null where the wait is not
        // such a fiber's, with nothing done.
        if (($answer = \cairo_select($cases, $timeout)) !== null) {
            return $answer;
        }
        if (Internal\Scheduler::onStack()) {
            return await(async(static fn (): array => select($cases, $timeout)));
        }
        throw new \LogicException('waiting on a Cairo\Channel must happen inside a request handler or an async() task');
    }
}

namespace Cairo\Channel {

    /** The channel was closed: no more sends, and nothing left to receive. */
    final class Closed extends \RuntimeException
    {
        public function __construct()
        {
            parent::__construct('channel closed');
        }
    }
}

namespace Cairo\Internal {

    use Cairo\Context;

    /** @internal a fiber waiting for an offload job, for a pool's connection or at a gate */
    final class Waiter
    {
        /** The id of its wait (Waits::park), 0 before it waits. */
        public int $op = 0;
        public bool $done = false;
        /** @var array{int|string|null, mixed, bool} */
        public array $result = [null, null, false];
        public ?\Throwable $error = null;

        /**
         * What this waiter waits for is there: [$key, $value, $ok] is its
         * result. False for a waiter that was done already.
         */
        public function wake(int|string $key, mixed $value, bool $ok): bool
        {
            if ($this->done) {
                return false;
            }
            $this->done = true;
            $this->result = [$key, $value, $ok];
            \cairo_wake($this->op);
            return true;
        }

        public function fail(\Throwable $error): bool
        {
            if ($this->done) {
                return false;
            }
            $this->done = true;
            $this->error = $error;
            \cairo_wake($this->op);
            return true;
        }
    }
}

<?php
/**
 * Cairo\Channel and select(): how the fibers of one PHP thread hand
 * values to one another and wait for one another.
 */

declare(strict_types=1);

namespace Cairo {

    /**
     * A channel between fibers of one PHP thread, as in Go: send() waits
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

        /**
         * @internal Do the first of select()'s $cases that can go now, tried in
         * a random order: [key, value, ok], or null when none can.
         *
         * @param array<int|string, Channel|array{Channel, mixed}> $cases
         * @return array{int|string, mixed, bool}|null
         */
        public static function firstReady(array $cases): ?array
        {
            $keys = array_keys($cases);
            if (isset($keys[1])) {
                shuffle($keys);
            }
            foreach ($keys as $key) {
                $case = $cases[$key];
                if ($case instanceof self) {
                    $r = $case->pollRecv();
                    if ($r[0]) {
                        return [$key, $r[1], $r[2]];
                    }
                } elseif ($case[0]->pollSend($case[1])) {
                    return [$key, null, true];
                }
            }
            return null;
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
        if ($cases === [] && $timeout === null) {
            throw new \InvalidArgumentException('select() with no cases and no timeout would wait forever');
        }
        foreach ($cases as $key => $case) {
            if (!$case instanceof Channel && !(is_array($case) && count($case) === 2 && ($case[0] ?? null) instanceof Channel)) {
                throw new \InvalidArgumentException("select() case '$key' must be a Channel or [Channel, value]");
            }
        }
        if (($ready = Channel::firstReady($cases)) !== null) {
            return $ready;
        }
        // A timeout that is NAN is none too, not a wait with no end. Asked
        // by name: opcache turns !($timeout > 0) into $timeout <= 0, which
        // NAN is not.
        if ($timeout !== null && ($timeout <= 0 || is_nan($timeout))) {
            return [null, null, false];
        }
        $ctx = Context::current();
        if (\Fiber::getCurrent() === null || $ctx->requestId === 0 || !Internal\Scheduler::running()) {
            if (Internal\Scheduler::onStack()) {
                return await(async(static fn (): array => select($cases, $timeout)));
            }
            throw new \LogicException('waiting on a Cairo\Channel must happen inside a request handler or an async() task');
        }

        // done() channels of other contexts close at their deadline, which the
        // wait below does not see: wake up then and look again. All of it on
        // hrtime()'s clock, as the deadlines are: the time of day is set, and
        // a wait counted by it ended early or late with the clock.
        $end = $timeout === null ? null : hrtime(true) / 1e9 + $timeout;
        while (true) {
            $now = hrtime(true);
            $doneAt = PHP_INT_MAX;
            foreach ($cases as $case) {
                if ($case instanceof Channel && ($at = $case->context()?->deadlineTick() ?? PHP_INT_MAX) > $now) {
                    $doneAt = min($doneAt, $at);
                }
            }
            $wait = $end === null ? -1.0 : max(0.0, $end - $now / 1e9);
            $forDone = false;
            if ($doneAt !== PHP_INT_MAX && ($wait < 0 || ($doneAt - $now) / 1e9 < $wait)) {
                $wait = ($doneAt - $now) / 1e9 + 0.001;
                $forDone = true;
            }
            $waiter = new Internal\Waiter();
            foreach ($cases as $key => $case) {
                if ($case instanceof Channel) {
                    $case->addReceiver($waiter, $key);
                } else {
                    $case[0]->addSender($waiter, $key, $case[1]);
                }
            }
            try {
                $ended = Internal\Scheduler::instance()->waits->park($ctx, $wait, $waiter, Internal\Waits::PARKED);
            } finally {
                foreach ($cases as $case) {
                    ($case instanceof Channel ? $case : $case[0])->remove($waiter);
                }
            }
            if ($waiter->done) {
                if ($waiter->error !== null) {
                    throw $waiter->error;
                }
                return $waiter->result;
            }
            if ($ended !== null) {
                $ctx->ended($ended);
                // A done() channel among the cases is now closed.
                if (($ready = Channel::firstReady($cases)) !== null) {
                    return $ready;
                }
                throw $ended === 'canceled' ? new Context\Canceled() : new Context\DeadlineExceeded();
            }
            if (!$forDone) {
                return [null, null, false];   // timeout
            }
            if (($ready = Channel::firstReady($cases)) !== null) {
                return $ready;
            }
        }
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

    /** @internal a fiber waiting in select(), for an offload job, for a pool's connection or at a gate */
    final class Waiter
    {
        /** The id of its wait (Waits::park), 0 before it waits. */
        public int $op = 0;
        public bool $done = false;
        /** @var array{int|string|null, mixed, bool} */
        public array $result = [null, null, false];
        public ?\Throwable $error = null;

        /**
         * Another fiber completed one of this waiter's cases. Whether it
         * did: false for a waiter that was done already, whose case the
         * channel then passes over (channel.c).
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

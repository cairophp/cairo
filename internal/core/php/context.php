<?php
/**
 * Cairo\Context: what the current fiber runs under, as Go's context.Context
 * is for a goroutine, with its deadline, its cancellation and its values.
 */

declare(strict_types=1);

namespace Cairo {

    /**
     * What the current fiber runs under: a deadline, a cancellation and
     * values, as Go's context.Context is for a goroutine.
     *
     * A request's fiber gets the context of its request, and an async() task
     * a child of the context that started it. A context lives on its PHP
     * thread: its deadline is a tick of the thread's clock (hrtime(), which
     * nobody sets), that the thread's own waits watch. Never a time of day:
     * a system clock that was set forward by more than a request may take
     * would have ended every request in flight at once.
     * When a fiber asks Go for an operation, the operation runs under the
     * Go context of its request, narrowed to this context's deadline.
     *
     * @method static self current() The context of the running code: its request's or its async() task's, or the one that run() has made current.
     */
    final class Context extends Internal\CurrentContext
    {
        // current() is the parent's, which is written in C (fibers.c): every
        // wait and every Context::get() asks for it, and a method in PHP
        // cost a PHP call around the C function that knows the answer.

        private static ?self $background = null;

        /** @var array<string, mixed> values set on this context */
        private array $values = [];
        /** @var list<callable> */
        private array $deferred = [];
        /** @internal This context or one above it came from withTimeout() and friends. */
        public readonly bool $scoped;
        /** @internal This context or one above it came from withoutCancel(): the end of its request is not its end. */
        public readonly bool $free;

        /**
         * @internal
         * @param int $requestId the request this context belongs to; 0 outside any
         * @param ?int $tick its deadline in hrtime() nanoseconds, the clock that the thread's timers run on; null for none
         */
        public function __construct(
            public readonly int $requestId,
            private readonly ?int $tick,
            private readonly ?self $parent = null,
            private readonly bool $derived = false,
            private readonly bool $detached = false,
        ) {
            $this->scoped = $derived || ($parent !== null && $parent->scoped);
            $this->free = $detached || ($parent !== null && $parent->free);
        }

        private bool $answered = false;

        /** @internal the request has been answered; its code is no longer stopped at the deadline */
        public function markAnswered(): void
        {
            $this->root()->answered = true;
        }

        /** @internal */
        public function answered(): bool
        {
            $root = $this;
            while ($root->parent !== null) {
                $root = $root->parent;
            }
            return $root->answered;
        }

        /** @internal the request's own context, which every other one derives from */
        public function root(): self
        {
            $root = $this;
            while ($root->parent !== null) {
                $root = $root->parent;
            }
            return $root;
        }

        /** @internal the context of a fiber that code under this one starts */
        public function child(): self
        {
            return new self($this->requestId, $this->tick, $this);
        }

        /**
         * Store a value for the current fiber and the async() tasks it starts.
         *
         * Values follow Go's context.WithValue: a child task sees its parent's
         * values, and a value set in a child stays in the child. Use this for
         * request state (user, tenant, trace id, a pooled connection) instead
         * of globals or static properties, which every fiber on the thread shares.
         */
        public static function set(string $key, mixed $value): void
        {
            self::current()->values[$key] = $value;
        }

        /** The value for $key in this fiber or its parents, or $default. */
        public static function get(string $key, mixed $default = null): mixed
        {
            for ($ctx = self::current(); $ctx !== null; $ctx = $ctx->parent) {
                if (array_key_exists($key, $ctx->values)) {
                    return $ctx->values[$key];
                }
            }
            return $default;
        }

        public static function has(string $key): bool
        {
            for ($ctx = self::current(); $ctx !== null; $ctx = $ctx->parent) {
                if (array_key_exists($key, $ctx->values)) {
                    return true;
                }
            }
            return false;
        }

        /** The value for $key; when there is none, store and return $make(). */
        public static function getOrSet(string $key, callable $make): mixed
        {
            if (self::has($key)) {
                return self::get($key);
            }
            $value = $make();
            self::set($key, $value);
            return $value;
        }

        /**
         * Run $fn when the current fiber ends (last deferred runs first). For a
         * request, that is after its response was sent. Under a context of
         * run() too: the fiber is what ends, not that context.
         */
        public static function defer(callable $fn): void
        {
            self::own()->deferred[] = $fn;
        }

        /**
         * @internal Run $fn when this context's fiber ends, after all that
         * defer() queues there: for what an extension ends with a request
         * (the transactions it left open), whichever of its fibers asks. A
         * fiber that has ended (a task asks that outlived its request) runs
         * it now.
         */
        public function atEnd(callable $fn): void
        {
            if ($this->finished) {
                $fn();
                return;
            }
            array_unshift($this->deferred, $fn);
        }

        private bool $finished = false;

        /** @internal whether finish() has run: the fiber of this context has ended */
        public function finished(): bool
        {
            return $this->finished;
        }

        /** @internal runs deferred callbacks and drops this fiber's values */
        public function finish(): void
        {
            // Most fibers defer nothing and set no value: asking first is
            // cheaper than the call and the write that find nothing.
            if ($this->deferred !== []) {
                while (($fn = array_pop($this->deferred)) !== null) {
                    try {
                        $fn();
                    } catch (\Throwable $e) {
                        \cairo_log('cairo: deferred callback failed: ' . $e);
                    }
                }
            }
            $this->finished = true;
            if ($this->values !== []) {
                $this->values = [];
            }
        }

        /**
         * The context that run() has made the current one of the fiber that
         * this one is bound to (null: this one). current() reads it in C, by
         * this name (running_of() in fibers.c).
         */
        private ?self $running = null;

        /** @internal the context of code that is bound to none: outside every request, or in a fiber that the app made */
        public static function background(): self
        {
            return self::$background ??= new self(0, null);
        }

        /**
         * @internal The context of the request that the running code belongs
         * to: current(), but in a fiber that the app made (new Fiber), which
         * has none, that of the code that resumed it. Its deadline is the
         * one that stops the code.
         */
        public static function owner(): self
        {
            $own = \cairo_fiber_context(true);
            return $own === null ? self::background() : ($own->running ?? $own);
        }

        /**
         * @internal The context that the running fiber started with, which
         * ends with it: its request's, or its async() task's, whatever run()
         * has made current since. What a fiber keeps until it ends (defer(),
         * a pool's connection) is kept under this one. A fiber that the app
         * made (new Fiber) keeps it with the code that resumed it.
         */
        public static function own(): self
        {
            return \cairo_fiber_context(true) ?? self::background();
        }

        /**
         * @internal $fiber (null: the thread's own stack) runs under $context
         * (null: none) from now on. What waits on the stack waits with the
         * thread, until the deadline of the context that is current there.
         */
        public static function bind(?\Fiber $fiber, ?self $context): void
        {
            $tick = $fiber === null && $context !== null ? $context->waitTick() : PHP_INT_MAX;
            \cairo_fiber_bind($fiber, $context, $context === null ? 0 : $context->requestId, $tick === PHP_INT_MAX ? 0 : $tick);
        }

        /** @internal deadlineTick() of the context that is current in the fiber that this one is bound to (cairo_stack_deadline()) */
        public function waitTick(): int
        {
            return ($this->running ?? $this)->deadlineTick();
        }

        /** The time of day at which the context ends, as the system's clock has it now, or null when it has no deadline. */
        public function deadline(): ?\DateTimeImmutable
        {
            if ($this->tick === null) {
                return null;
            }
            $at = microtime(true) + ($this->tick - hrtime(true)) / 1e9;
            return \DateTimeImmutable::createFromFormat('U.u', sprintf('%.6F', $at)) ?: null;
        }

        /** Seconds left before the deadline, or INF when there is none. */
        public function remaining(): float
        {
            return $this->tick === null ? INF : max(0, $this->tick - hrtime(true)) / 1e9;
        }

        /** Why the context ended (it, or a context it derives from), or null while it is live. */
        public function err(): ?Context\ContextException
        {
            return ($ended = $this->endedAs()) === null ? null : $this->errorOf($ended);
        }

        /** @internal The exception of this context, which ended as $ended: what a wait under it throws. */
        public function errorOf(string $ended): Context\ContextException
        {
            if ($ended !== 'task_failed') {
                return $ended === 'canceled' ? new Context\Canceled() : new Context\DeadlineExceeded();
            }
            for ($ctx = $this; $ctx->cause === null && $ctx->parent !== null; $ctx = $ctx->parent) {
            }
            return new Context\TaskFailed($ctx->cause);
        }

        /** @internal how the context ended ('canceled', 'deadline_exceeded' or 'task_failed'), or null while it is live */
        public function endedAs(): ?string
        {
            for ($ctx = $this; $ctx !== null; $ctx = $ctx->detached ? null : $ctx->parent) {
                if ($ctx->ended !== null) {
                    return $ctx->ended;
                }
            }
            // Its own deadline is the earliest of those above it.
            return $this->tick !== null && hrtime(true) >= $this->tick ? 'deadline_exceeded' : null;
        }

        /** @internal whether the deadline has passed, however the context ended: a client that left has ended it before */
        public function overdue(): bool
        {
            return $this->tick !== null && hrtime(true) >= $this->tick;
        }

        /** @internal the deadline in hrtime() nanoseconds; PHP_INT_MAX when there is none */
        public function deadlineTick(): int
        {
            return $this->tick ?? PHP_INT_MAX;
        }

        /** @internal whether this context is $other or derives from it, so that it ends when $other does */
        public function within(self $other): bool
        {
            for ($ctx = $this; $ctx !== null; $ctx = $ctx->detached ? null : $ctx->parent) {
                if ($ctx === $other) {
                    return true;
                }
            }
            return false;
        }

        /** @var array<string, mixed> values Go middleware set on the request (root context only) */
        private array $goValues = [];
        /** cancel() was called on it */
        private bool $canceledHere = false;
        /** @var array<int, true> the Go operations running under this derived context, by id */
        private array $goOps = [];
        /** @var ?\WeakMap<self, Channel> done() channels, woken when cancel() ends their context */
        private static ?\WeakMap $doneChannels = null;

        /** @internal */
        public function setGoValues(array $values): void
        {
            $this->goValues = $values;
        }

        /**
         * A value Go middleware attached to the request, such as 'request_id'
         * from Middleware::requestId(). Values PHP code stores are read with
         * Context::get().
         */
        public function value(string $key, mixed $default = null): mixed
        {
            $root = $this->root();
            return array_key_exists($key, $root->goValues) ? $root->goValues[$key] : $default;
        }

        /**
         * A child context that ends $seconds from now, or earlier if this one
         * ends. Run code under it with run(): every Cairo call it makes (HTTP,
         * gRPC, sockets, SQL, sleep, channels, async() tasks) ends with it.
         * A time of thirty years or more (INF, PHP_INT_MAX) is no deadline:
         * the context then ends when this one does or when it is canceled,
         * as one of withCancel() does.
         */
        public function withTimeout(float $seconds): self
        {
            return $this->derive($seconds);
        }

        /** Like withTimeout(), with an absolute time. */
        public function withDeadline(\DateTimeInterface|float $at): self
        {
            $at = $at instanceof \DateTimeInterface ? (float) $at->format('U.u') : $at;
            return $this->derive($at - microtime(true));
        }

        /** A child context that ends when cancel() is called on it, or when this one ends. */
        public function withCancel(): self
        {
            return $this->derive(null);
        }

        /**
         * A child context that does not end when this one does, for the
         * cleanup that must still reach a server after a request was
         * canceled or passed its deadline: giving back a lock, telling a
         * peer goodbye. It ends $seconds from now, and keeps this one's
         * values. Go's context.WithoutCancel(), with the time the cleanup
         * may take:
         * `$ctx->withoutCancel(2)->run(fn () => $lock->release())`.
         *
         * $seconds is the whole bound of what runs under it: the deadline
         * of the request stops no code there, so keep it as short as the
         * cleanup needs. A time that is not finite is refused, and thirty
         * years is the longest that is counted. This is for
         * what a `catch` or a `finally` does on the way out; the rest of
         * the request's code is stopped at the request's deadline as
         * before. PDO::rollBack() needs none: Cairo runs it so by itself.
         */
        public function withoutCancel(float $seconds): self
        {
            if (!is_finite($seconds)) {
                throw new \ValueError('withoutCancel() needs a finite number of seconds');
            }
            return new self($this->requestId, hrtime(true) + (int) (min(max(0.0, $seconds), self::LONGEST) * 1e9), $this, true, true);
        }

        /**
         * The longest time a deadline is counted for, in seconds: thirty
         * years. The thread's clock counts nanoseconds, and a longer time
         * does not fit it (a wait's own limit has the same bound,
         * Waits::park()).
         */
        private const LONGEST = 1e9;

        private function derive(?float $timeout): self
        {
            $tick = $this->tick;
            if ($timeout !== null) {
                // Not more than none (negative, NAN) is none: the context is
                // past its deadline at once. Not max(), which is NAN for NAN
                // from PHP 8.4 on, nor a negated comparison, which opcache
                // turns round. Thirty years or more is no deadline of its own.
                $timeout = $timeout > 0 ? $timeout : 0.0;
                if ($timeout < self::LONGEST) {
                    $at = hrtime(true) + (int) ($timeout * 1e9);
                    $tick = $tick === null ? $at : min($tick, $at);
                }
            }
            return new self($this->requestId, $tick, $this, true);
        }

        /**
         * @internal What a Go operation asked for under this scoped context
         * runs under, besides its request's own context: the tick of its
         * deadline, on the clock that Go's timers count on too, INF when
         * there is none (Go takes 0.0 for a context that is not scoped).
         * Throws when the context has ended, which Go would not know.
         */
        public function goScope(): float
        {
            $this->throwIfDone();
            return $this->tick ?? INF;
        }

        /** @internal Go operation $id began under this context: cancel() ends it. */
        public function goOpBegan(int $id): void
        {
            for ($ctx = $this; $ctx !== null && $ctx->scoped; $ctx = $ctx->detached ? null : $ctx->parent) {
                if ($ctx->derived) {
                    $ctx->goOps[$id] = true;
                }
            }
        }

        /** @internal Go operation $id, begun under this context, is over. */
        public function goOpEnded(int $id): void
        {
            for ($ctx = $this; $ctx !== null && $ctx->scoped; $ctx = $ctx->detached ? null : $ctx->parent) {
                unset($ctx->goOps[$id]);
            }
        }

        /**
         * End this context (and the ones derived from it): Cairo calls running
         * under it throw Context\Canceled, and its done() channel closes. Only
         * contexts made with withTimeout(), withDeadline() or withCancel() can
         * be canceled.
         */
        public function cancel(): void
        {
            if (!$this->derived) {
                throw new \LogicException('only a context made with withTimeout(), withDeadline() or withCancel() can be canceled');
            }
            if ($this->canceledHere) {
                return;
            }
            $this->canceledHere = true;
            $this->ended ??= 'canceled';
            foreach ($this->goOps as $id => $_) {
                \cairo_op_cancel($id);   // what waits in Go under it
            }
            $this->wake();
        }

        /** This context has ended, here and now: wakes what waits under it on the thread. */
        private function wake(): void
        {
            if (\cairo_parked() !== 0) {
                Internal\Scheduler::instance()->waits->end($this);
            }
            foreach (self::$doneChannels ?? [] as $ch) {
                if ($ch->isClosed()) {
                    $ch->contextEnded();
                }
            }
        }

        private ?\Throwable $cause = null;   // what left a task of go() and ended this context

        /**
         * @internal A task under this context let $cause out (tasks.php): the
         * context whose end is the task's ends, the request's own or the one
         * of withoutCancel() above the task, and each wait under that one
         * throws Context\TaskFailed. False where it has ended or been answered.
         */
        public function fail(\Throwable $cause): bool
        {
            for ($ctx = $this; !$ctx->detached && $ctx->parent !== null;) {
                $ctx = $ctx->parent;
            }
            if ($ctx->ended !== null || $ctx->finished || $ctx->answered) {
                return false;
            }
            $ctx->ended = 'task_failed';
            $ctx->cause = $cause;
            if (!$ctx->detached) {
                Internal\Scheduler::instance()->failedRequests[$ctx->requestId] = true;   // Go asks no scope of it
            }
            $ctx->wake();
            return true;
        }

        /**
         * Run $fn with this context as the current one, in the current fiber;
         * returns what $fn returns. `$ctx->withTimeout(0.5)->run(fn () => $client->get($url))`.
         */
        public function run(callable $fn): mixed
        {
            $fiber = \Fiber::getCurrent();   // null: the thread's own stack, where a classic request runs
            // The fiber stays bound to the context it started with, which is
            // what ends with it (own()). Code that no request's fiber runs (a
            // fiber that the app made, a script with no scheduler) is bound
            // for as long as $fn runs, to a context of its own: one is bound
            // to one fiber, or the current context of one would be the other's.
            $own = \cairo_fiber_context();
            $mine = $own === null ? $this->child() : null;
            $own ??= $mine;
            $prev = $own->running;
            $own->running = $this;
            if ($mine !== null || $fiber === null) {
                self::bind($fiber, $own);   // the stack's deadline is the current context's
            }
            try {
                return $fn($this);
            } finally {
                $own->cut += (int) ($this->endedAs() !== null);
                $own->running = $prev;
                if ($mine !== null) {
                    $mine->finish();
                    self::bind($fiber, null);
                } elseif ($fiber === null) {
                    self::bind(null, $own);
                }
            }
        }

        /**
         * How often a context that run() made current in this one's fiber
         * had ended when its code came back: what that code was waiting
         * for then was cut off (a connection in the middle of its answer).
         */
        private int $cut = 0;

        /** @internal Changes when what the fiber of this context held may have been cut off in the middle (a pool's connection). */
        public function cut(): int
        {
            return $this->cut;
        }

        /** @var ?string how this context ended, once that is known: 'canceled', 'deadline_exceeded' or 'task_failed' */
        private ?string $ended = null;
        private ?Channel $done = null;

        /**
         * A channel that is closed when this context ends (deadline passed or
         * canceled), for select(): `select(['job' => $jobs, 'done' => $ctx->done()])`.
         * It never carries values.
         */
        public function done(): Channel
        {
            if ($this->done === null) {
                $this->done = Channel::forContext($this);
                self::$doneChannels ??= new \WeakMap();
                self::$doneChannels[$this] = $this->done;
            }
            return $this->done;
        }

        /**
         * @internal This fiber's context ended, as Go reported or a wait on
         * the thread found. Its parents ended too when the cause is theirs:
         * a cancel, or the deadline they share.
         */
        public function ended(string $why): void
        {
            // Not 'task_failed': the request's own context says so already (fail()).
            for ($ctx = $why === 'task_failed' ? null : $this; $ctx !== null; $ctx = $ctx->detached ? null : $ctx->parent) {
                if ($why === 'canceled' && $ctx->canceledHere) {
                    return;   // the cancel came from here: what it derives from goes on
                }
                if ($ctx->ended === null && ($why === 'canceled' || ($ctx->tick !== null && $this->tick !== null && $ctx->tick <= $this->tick))) {
                    $ctx->ended = $why;
                }
            }
        }

        public function throwIfDone(): void
        {
            if (($ended = $this->endedAs()) !== null) {
                throw $this->errorOf($ended);
            }
        }
    }
}

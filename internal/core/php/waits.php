<?php
/**
 * The waits that never leave the PHP thread: a fiber in sleep(), blocked in
 * select() or waiting on a socket parks here and runs again when its time is
 * up, another fiber wakes it, its socket is ready, or its context ends.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\Context;

    /** The parked fibers of one PHP thread and their timers. */
    final class Waits
    {
        /** What a fiber waits in, as cairo_wait_ended() tells it to a probe (threadWaits in probe.go). */
        public const SLEEP = 0;
        public const PARKED = 1;
        public const SOCKET = 2;
        public const SOCKETS = 3;
        public const OFFLOAD = 4;

        /**
         * @internal The id of the thread's last wait: each one takes the
         * next. The thread's, as its waits in C are: static, so that
         * taking one is no call. A fiber that a channel parks from C takes
         * its id from numbers far above these (channel.c).
         */
        public static int $lastId = 0;

        /** @var array<int, \Fiber|true> the id of a wait => who closed its socket (closed()); true: the thread's own stack did */
        private array $closers = [];

        /**
         * Park the current fiber for at most $seconds (below 0: no limit),
         * until wake() with the id that $waiter got in `op`, or until $ctx
         * ends. Returns how $ctx ended ('canceled' or 'deadline_exceeded'),
         * or null: the time was up, or the waiter was woken and says so.
         * $kind is one of the constants above; it has no default, because
         * one that names a constant is evaluated again at every call. The
         * thread keeps the fiber and its timer in C (cairo_park() in
         * parked.c).
         */
        public function park(Context $ctx, float $seconds, ?Waiter $waiter, int $kind): ?string
        {
            if ($ctx->requestId === 0) {
                throw new \LogicException('Cairo I/O must run inside a request handler or an async() task');
            }
            if (($ended = $ctx->endedAs()) !== null) {
                return $ended;
            }
            $at = $ctx->deadlineTick();
            // A limit of thirty years or more is none: it would not fit the clock.
            if ($seconds >= 0 && $seconds < 1e9 && ($limit = hrtime(true) + (int) ($seconds * 1e9)) < $at) {
                $at = $limit;
            }
            $id = ++self::$lastId;
            if ($waiter !== null) {
                $waiter->op = $id;
            }
            \cairo_park($id, $ctx, $ctx->requestId, $at, $kind);
            return $ctx->endedAs();
        }

        /**
         * @internal For a fiber that has more to run and lets the others of
         * its thread go first: parks it under $ctx until the thread has
         * nothing else to run, for $seconds at most (cairo_give_way() in
         * parked.c). Its code did not ask to wait, so nothing is thrown: a
         * context that ended ends the wait, and the code finds that out
         * where it would have. A request whose client left goes on giving
         * way until its deadline, or it would keep the thread for itself
         * until then; past the deadline its code is on its way out and
         * runs to its end. Only where cairo_fiber_may_give_way() allows it
         * (giveway.c).
         */
        public function giveWay(Context $ctx, float $seconds): void
        {
            if ($ctx->requestId === 0 || $ctx->overdue()) {
                return;
            }
            $at = min($ctx->deadlineTick(), hrtime(true) + (int) ($seconds * 1e9));
            \cairo_give_way(++self::$lastId, $ctx, $ctx->requestId, $at);
        }

        /**
         * Cairo\sleep() and the hooked sleep functions: throws when the
         * fiber's context ends first. A time that is not more than none
         * (negative, NAN) is none, by a comparison: max(0.0, NAN) is 0.0
         * on PHP 8.3 and NAN from PHP 8.4 on, which park() takes for no
         * limit.
         */
        public function sleep(float $seconds): void
        {
            if (\cairo_sleep($seconds)) {
                return;   // a fiber of a request: parked from C, with no call of PHP's (under.c)
            }
            $ctx = Context::current();
            if (($ended = $this->park($ctx, $seconds > 0 ? $seconds : 0.0, null, self::SLEEP)) !== null) {
                throw self::exceptionOf($ctx, $ended);
            }
        }

        /**
         * Suspend the current fiber until socket $fd is readable (or
         * writable), for $seconds at most (below 0: no limit). Returns
         * whether it is; false when the time was up, and null when the
         * socket was closed meanwhile (closing()). Throws when $ctx ends
         * first. The thread's loop watches the socket and wakes the fiber
         * (cairo_wait_socket() in sockets.c); one fiber waits on a socket at
         * a time.
         */
        public function socket(Context $ctx, int $fd, bool $write, float $seconds): ?bool
        {
            $at = self::until($ctx, $seconds);
            $id = ++self::$lastId;
            return $this->waited($ctx, $id, \cairo_wait_socket($fd, $write ? 2 : 1, $id, $ctx, $ctx->requestId, $at));
        }

        /**
         * socket() for the first of several sockets, as curl waits: any of
         * $read readable or any of $write writable. None at all waits out
         * the time. Says whether one became ready; null when one was closed
         * meanwhile.
         *
         * @param list<int> $read
         * @param list<int> $write
         */
        public function sockets(Context $ctx, array $read, array $write, float $seconds): ?bool
        {
            $events = array_fill_keys($read, 1);
            foreach ($write as $fd) {
                $events[$fd] = ($events[$fd] ?? 0) | 2;
            }
            $at = self::until($ctx, $seconds);
            $id = ++self::$lastId;
            return $this->waited($ctx, $id, \cairo_wait_sockets($events, $id, $ctx, $ctx->requestId, $at));
        }

        /**
         * Descriptor $fd is about to be closed. A fiber that waits on it is
         * in the middle of a read or a write, which holds what the caller
         * frees after the close. Ends that wait and returns its id, for
         * closed(); 0 when no fiber waits on $fd. Not for where fibers
         * cannot switch.
         */
        public function closing(int $fd): int
        {
            return \Fiber::getCurrent() === null && !Scheduler::onStack() ? 0 : \cairo_wake_socket($fd);
        }

        /**
         * The descriptor of wait $id, which closing() ended, is closed.
         * Waits, under no context, until the fiber that waited has gone on:
         * it runs until it has left its call, since this one runs again only
         * when that one suspends or ends.
         */
        public function closed(int $id): void
        {
            $fiber = \Fiber::getCurrent();
            $this->closers[$id] = $fiber ?? true;
            if ($fiber !== null) {
                \cairo_suspend();
            } else {
                Scheduler::instance()->drive(fn (): bool => !isset($this->closers[$id]));
            }
        }

        /** What a wait on sockets says once it is over: $ready, or null when closing() ended it, whose fiber (closed()) now follows this one. */
        private function waited(Context $ctx, int $id, ?bool $ready): ?bool
        {
            if ($ready === null) {
                $closer = $this->closers[$id] ?? null;
                unset($this->closers[$id]);
                if ($closer instanceof \Fiber) {
                    Scheduler::instance()->ready($closer);
                }
                return null;
            }
            if (!$ready && ($ended = $ctx->endedAs()) !== null) {
                throw self::exceptionOf($ctx, $ended);
            }
            return $ready;
        }

        /**
         * A wait on sockets begins under $ctx, for $seconds at most: the
         * tick of hrtime()'s clock at which its time is up. Throws when $ctx
         * has ended.
         */
        private static function until(Context $ctx, float $seconds): int
        {
            if ($ctx->requestId === 0) {
                throw new \LogicException('Cairo I/O must run inside a request handler or an async() task');
            }
            if (($ended = $ctx->endedAs()) !== null) {
                throw self::exceptionOf($ctx, $ended);
            }
            $at = $ctx->deadlineTick();
            // A limit of thirty years or more is none: it would not fit the clock.
            if ($seconds >= 0 && $seconds < 1e9 && ($limit = hrtime(true) + (int) ($seconds * 1e9)) < $at) {
                $at = $limit;
            }
            return $at;
        }

        /** @internal The exception of $ctx, which ended as $ended while a fiber waited under it. */
        public static function exceptionOf(Context $ctx, string $ended): \Throwable
        {
            $ctx->ended($ended);
            return $ctx->errorOf($ended);
        }

        /**
         * $ctx ended, and whoever calls has marked how: wake the fibers that
         * wait under it or under a context that derives from it.
         */
        public function end(Context $ctx): void
        {
            foreach (\cairo_parked_under($ctx->requestId) as $id => $waiting) {
                if ($waiting->within($ctx)) {
                    \cairo_wake($id);
                }
            }
        }
    }
}

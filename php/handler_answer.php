<?php
/**
 * How a call from the app's Go code is answered (cairo.Call): the scheduler
 * hands each "handler" event to HandlerAnswer::answer(), inside the call's
 * fiber. A call is a request: it has a context of its own, which ends with
 * the caller's, and what a request has for itself.
 */

declare(strict_types=1);

namespace Cairo {

    /**
     * Declares a handler that the app's Go code calls by name, with
     * cairo.Call(ctx, 'orders.paid', $in, &$out): a consumer of a queue or a
     * timer that Go runs (cairo.OnStart) and whose work is PHP's. A program
     * (`cairo run`) calls it before its servers start.
     *
     *     handle('orders.paid', function (array $order, Context $ctx) use ($orders): array {
     *         return ['ok' => $orders->markPaid((int) $order['id'])];
     *     });
     *
     * A call runs as a request does: in a fiber of its own, under a context
     * that ends with the caller's, and it counts against
     * Config::maxInFlight(). What the handler returns goes back to Go as a
     * copy. An exception fails the call: a Cairo\NativeException with its
     * kind, anything else as "php" with its message, and its trace in the log.
     *
     * A name is lowercase words of letters, digits and underscores joined by
     * dots, 64 bytes at most. Go reaches the handlers declared here and
     * nothing else of the app's PHP.
     *
     * @param callable(array<mixed>, Context): mixed $handler
     */
    function handle(string $name, callable $handler): void
    {
        Internal\Main::settings('Cairo\handle()')?->handle($name, $handler);
    }
}

namespace Cairo\Internal {

    use Cairo\Context;
    use Cairo\NativeException;

    /** Runs the handler App::handle() declared and sends what it returned; one per PHP thread. */
    final class HandlerAnswer implements Answer
    {
        public function __construct(private readonly Scheduler $scheduler)
        {
        }

        /** @param array<string, mixed> $event */
        public function answer(array $event): void
        {
            $id = (int) $event['id'];
            try {
                $handler = $this->scheduler->resolve((int) $event['handler']);
                $args = $event['args'] ?? null;
                if (!is_array($args)) {
                    throw new NativeException('arguments', 'a handler takes an array, and its caller passed ' . get_debug_type($args));
                }
                $result = \cairo_guard(static fn (): mixed => $handler($args, Context::current()), true);
                $ok = true;
            } catch (\Throwable $e) {
                [$ok, $result] = [false, self::failure($e)];
            }
            Context::current()->markAnswered();
            try {
                // The form of a gRPC answer, whose status code a handler has
                // no use for: the result in wire's form, or a failure's text.
                \cairo_respond_grpc($id, $ok, 0, $result);
            } catch (\Throwable $e) {
                // A result that cannot cross: a resource, or nested too deep.
                \cairo_respond_grpc($id, false, 0, "result\0" . $e->getMessage());
            }
        }

        /**
         * What Go gets when the handler threw: the kind, a zero byte, the
         * message. A NativeException names its own kind, as cairo.Error
         * does the other way. Anything else is "php" with its message, for
         * the app's own Go code and no client, and the log has the trace.
         */
        private static function failure(\Throwable $e): string
        {
            if ($e instanceof NativeException) {
                return $e->kind . "\0" . $e->getMessage();
            }
            if ($e instanceof Context\DeadlineExceeded) {
                return "deadline_exceeded\0" . $e->getMessage();
            }
            if ($e instanceof Context\Canceled) {
                return "canceled\0" . $e->getMessage();
            }
            if (!$e instanceof Context\ContextException) {
                \cairo_log('cairo: ' . $e);   // a failed task and a deadlock were logged when they happened
            }
            return "php\0" . $e->getMessage();
        }

        /** @param array<string, mixed> $event */
        public function route(array $event): string
        {
            return $this->scheduler->app()->routeName((int) $event['handler']);
        }
    }

    Scheduler::answerWith('handler', static fn (Scheduler $scheduler): Answer => new HandlerAnswer($scheduler));
}

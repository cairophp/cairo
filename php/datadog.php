<?php
/**
 * Datadog's tracer (the ddtrace extension) where one PHP request serves all
 * of a thread's requests: fiber and isolated mode. The tracer makes its
 * root span for a PHP request, which here is the thread's, so each span of
 * a request came as a trace of its own. With the extension loaded, every
 * HTTP request, gRPC call and call of a handler from Go gets its root span
 * on a stack of its own, and a task of async() or go() starts on a stack
 * below the span that started it, so its spans are in its request's trace.
 * The fibers of a thread are used again, so the
 * tracer's own tie between a fiber and the one that made it is not the
 * request's.
 *
 * All of it is the tracer's hooks on Cairo's own functions: no request pays
 * for it where the extension is not loaded. Classic mode needs none of
 * this: there a request is a PHP request, as under PHP-FPM.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\Http;
    use DDTrace\HookData;
    use DDTrace\SpanStack;

    Scheduler::onStart(static function (Scheduler $scheduler): void {
        if (\extension_loaded('ddtrace') && \function_exists('DDTrace\install_hook') && !$scheduler->app()->classic()) {
            Datadog::start();
        }
    });

    /** @internal */
    final class Datadog
    {
        public static function start(): void
        {
            // What Datadog documents for a script that lives on: no root span
            // for the PHP request, and a trace is sent when its own root closes.
            \cairo_datadog_lives_on();
            \DDTrace\install_hook(HttpAnswer::class . '::answer', self::request(...));
            \DDTrace\install_hook('cairo_respond_http', self::answered(...));
            \DDTrace\install_hook(GrpcAnswer::class . '::answer', self::call(...));
            \DDTrace\install_hook(HandlerAnswer::class . '::answer', self::handled(...));
            \DDTrace\install_hook('cairo_respond_grpc', self::replied(...));
            \DDTrace\install_hook(__NAMESPACE__ . '\spawnTask', self::task(...));
            \DDTrace\install_hook(Spawned::class . '::start', self::spawned(...));
        }

        /** The root span of a request, open for as long as HttpAnswer::answer() runs. */
        private static function request(HookData $hook): void
        {
            $event = $hook->args[0];
            $span = $hook->span(new SpanStack());
            $span->name = 'web.request';
            $span->type = 'web';
            // The route as it was declared, never the path: a path is the client's to choose.
            $route = $hook->instance->route($event);
            $span->resource = $route !== '' ? $route : $event['method'];
            $span->meta['component'] = 'cairo';
            $span->meta['span.kind'] = 'server';
            $span->meta['http.method'] = $event['method'];
            $span->meta['http.url'] = $event['path'];
            $request = new Http\Request($event);
            \DDTrace\consume_distributed_tracing_headers(static fn (string $name): ?string => $request->header($name));
        }

        /** cairo_respond_http($id, $status, ...): the status, on the request's root span. */
        private static function answered(HookData $hook): void
        {
            $root = \DDTrace\root_span();
            if ($root !== null) {
                $root->meta['http.status_code'] = (string) $hook->args[1];
            }
        }

        /**
         * The root span of a gRPC call, open for as long as GrpcAnswer::answer()
         * runs. A trace that the caller brings is not continued: its metadata
         * does not reach PHP.
         */
        private static function call(HookData $hook): void
        {
            $event = $hook->args[0];
            $span = $hook->span(new SpanStack());
            $span->name = 'grpc.server';
            $span->type = 'rpc';
            $span->resource = $hook->instance->route($event);
            $span->meta['component'] = 'cairo';
            $span->meta['span.kind'] = 'server';
            $span->meta['rpc.system'] = 'grpc';
            $span->meta['rpc.method'] = (string) $event['method'];
        }

        /** The root span of a handler that Go called (cairo.Call()), named by the handler. */
        private static function handled(HookData $hook): void
        {
            $span = $hook->span(new SpanStack());
            $span->name = 'cairo.handler';
            $span->resource = \substr($hook->instance->route($hook->args[0]), \strlen('handler:'));
            $span->meta['component'] = 'cairo';
            $span->meta['span.kind'] = 'server';
        }

        /**
         * cairo_respond_grpc($id, $ok, $code, $message): how a gRPC call or a
         * handler ended, on its root span. A failure's text is what the caller
         * gets, which says no more than the log does.
         */
        private static function replied(HookData $hook): void
        {
            $root = \DDTrace\root_span();
            if ($root === null) {
                return;
            }
            [, $ok, $code, $message] = $hook->args;
            if ($root->name === 'grpc.server') {
                $root->meta['rpc.grpc.status_code'] = (string) $code;
                if (!$ok) {
                    $root->meta['error.type'] = 'grpc status ' . $code;
                    $root->meta['error.message'] = (string) $message;
                }
            } elseif (!$ok && $root->name === 'cairo.handler') {
                [$kind, $text] = \explode("\0", (string) $message, 2) + [1 => ''];
                $root->meta['error.type'] = $kind;
                $root->meta['error.message'] = $text;
            }
        }

        /** spawnTask($parent, $fn): the task begins below the span that is active where it is started. */
        private static function task(HookData $hook): void
        {
            $span = \DDTrace\active_span();
            if ($span !== null) {
                $fn = $hook->args[1];
                $hook->overrideArguments([$hook->args[0], static fn (): mixed => self::below($span, $fn, [])]);
            }
        }

        /** Spawned::start($parent, $fn, $args, $group): a task of go() begins there too. */
        private static function spawned(HookData $hook): void
        {
            $span = \DDTrace\active_span();
            if ($span !== null) {
                [$parent, $fn, $args, $group] = $hook->args;
                $hook->overrideArguments([$parent, static fn (): mixed => self::below($span, $fn, $args), [], $group]);
            }
        }

        /**
         * Runs $fn(...$args) on a new stack below $span.
         *
         * @param array<int|string, mixed> $args
         */
        private static function below(object $span, callable $fn, array $args): mixed
        {
            $before = \DDTrace\active_stack();
            \DDTrace\switch_stack($span);
            \DDTrace\create_stack();
            try {
                return $fn(...$args);
            } finally {
                \DDTrace\switch_stack($before);
            }
        }
    }
}

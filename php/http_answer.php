<?php
/**
 * How an HTTP request is answered: the scheduler hands each "http" event to
 * HttpAnswer::answer(), inside the request's fiber.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\App;
    use Cairo\Context;
    use Cairo\Http;

    /** Runs the handler of an HTTP request and sends its response; one per PHP thread. */
    final class HttpAnswer implements Answer
    {
        private readonly App $app;
        /** @var array<int, mixed> route id => its handler, a framework object already wrapped */
        private array $handlers = [];
        /** Whether a request in fiber mode starts its session as it begins (session.auto_start); null until the first one. */
        private ?bool $startsSession = null;

        public function __construct(private readonly Scheduler $scheduler)
        {
            $this->app = $scheduler->app();
        }

        private function handler(int $id): mixed
        {
            if (array_key_exists($id, $this->handlers)) {
                return $this->handlers[$id];
            }
            $handler = $this->scheduler->resolve($id);
            if (is_object($handler) && !$handler instanceof \Closure) {
                $handler = Http\Adapter::wrap($handler);
            }
            return $this->handlers[$id] = $handler;
        }

        private function beforeTheFirst(): bool
        {
            Superglobals::keepThreads();
            return Session::starts();
        }

        /** @param array<string, mixed> $event */
        public function answer(array $event): void
        {
            $isolated = $this->scheduler->isolated;
            $id = (int) $event['id'];
            try {
                // Inside the try: parsing a request's input can warn (past
                // max_input_vars), and an app's error handler may throw.
                if ($isolated) {
                    Superglobals::fill($event);
                } else {
                    $this->startsSession ??= $this->beforeTheFirst();
                    \cairo_request_begin($event);
                    if ($this->startsSession) {
                        \cairo_session_auto_start();   // it has its cookies
                    }
                }
                if (isset($event['files'])) {
                    Form::track($event['files'], $id);
                }
                $handler = $this->handler((int) $event['route']);
                if ($isolated) {
                    $response = self::run($handler, new Http\Request($event));
                } else {
                    $returned = \cairo_guard($handler, false, new Http\Request($event), Context::current());
                    $used = \cairo_request_used();
                    $response = $used === 0 && $returned instanceof Http\Response
                        ? $returned
                        : self::ended($returned, $used);
                }
                if (($writer = $response->writer()) !== null) {
                    \cairo_guard(static fn () => $writer($response->headers));
                }
            } catch (Context\DeadlineExceeded) {
                HttpOutput::abandon();
                $response = Http\Response::text("Gateway Timeout\n", 504);
            } catch (Context\Canceled) {
                // The client went away; nobody reads this, and it is not an error.
                HttpOutput::abandon();
                $response = Http\Response::text("Client Closed Request\n", 499);
            } catch (\Throwable $e) {
                HttpOutput::abandon();
                if (!$e instanceof Context\ContextException) {
                    \cairo_log('cairo: ' . $e);   // a failed task and a deadlock were logged when they happened
                }
                $response = Http\Response::text("Internal Server Error\n", 500);
            }
            if (\cairo_session_open()) {
                Session::save();   // before the answer: the visitor's next request can follow it at once
            }
            if (isset($event['files'])) {
                Form::untrack($event['files']);   // Go removes what is left once we respond
            }
            $began = HttpOutput::$began[$id] ?? 0;
            if ($began === 0) {
                Context::current()->markAnswered();
                \cairo_respond_http($id, $response->status, $response->headers, $response->body);
                return;
            }
            unset(HttpOutput::$began[$id]);
            if ($began === HttpOutput::STREAMING) {
                // The head is with the client: all that is left to say is
                // how the handler ended, and Go ends the stream by it.
                Context::current()->markAnswered();
                \cairo_respond_http($id, $response->status, [], '');
            }
        }

        /**
         * Runs the handler in isolated mode, where each one is asked for
         * its page.
         */
        private static function run(mixed $handler, Http\Request $request): Http\Response
        {
            $out = HttpOutput::classic();
            try {
                $returned = \cairo_guard($handler, false, $request, Context::current());
            } finally {
                $page = $out?->end();
            }
            return self::answered($returned, \cairo_request_used(), $out, $page);
        }

        /** The answer of a handler in fiber mode that returned no Response, or used some of PHP's own ways to answer ($used). */
        private static function ended(mixed $returned, int $used): Http\Response
        {
            if ($used === 0) {
                return self::response($returned);
            }
            if ($returned !== null && !isset(HttpOutput::$began[Context::current()->requestId])) {
                \cairo_request_stray();   // what it wrote beside its answer goes where the server's output goes
            }
            $out = HttpOutput::page();
            return self::answered($returned, $used, $out, $out?->end());
        }

        /**
         * A handler's answer is what it returned, or, when that is nothing,
         * what it wrote with echo, under the status and the headers that it
         * set (header(), http_response_code(), setcookie()): PHP's own way,
         * which exit() ends too. flush() sends what is written so far, and
         * the answer is a stream from then on.
         */
        private static function answered(mixed $returned, int $used, ?HttpOutput $out, ?string $page): Http\Response
        {
            if ($out?->stream !== null) {
                $out->stream->write($page);
                // One without a body can stand for the stream (Adapter::fromSymfony()).
                if ($returned !== null && !($returned instanceof Http\Response && $returned->body === '')) {
                    \cairo_log('cairo: the Response of a handler was not sent: its answer had begun with what it wrote before (flush(), or a large output)');
                }
                return new Http\Response();
            }
            if ($returned === null) {
                [$status, $headers] = HttpOutput::head();
                return new Http\Response($status, $headers, (string) $page);
            }
            $response = self::response($returned);
            if ($used === 0) {
                return $response;
            }
            // A Response names its own status. A value's 200 is Cairo's guess.
            return $returned instanceof Http\Response
                ? $response->withHeaders(HttpOutput::beside($response->headers))
                : new Http\Response(http_response_code() ?: 200, HttpOutput::beside($response->headers, true), $response->body);
        }

        private static function response(mixed $returned): Http\Response
        {
            return match (true) {
                $returned instanceof Http\Response => $returned,
                is_string($returned) => Http\Response::text($returned),
                default => Http\Response::json($returned),
            };
        }

        /** @param array<string, mixed> $event */
        public function route(array $event): string
        {
            return $this->app->routeName((int) $event['route']);
        }
    }

    Scheduler::answerWith('http', static fn (Scheduler $scheduler): Answer => new HttpAnswer($scheduler));
}

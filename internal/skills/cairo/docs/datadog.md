# Datadog and other tracing extensions

A tracer, a profiler or a debugger that is a PHP extension (Datadog's
`ddtrace`, Xdebug, Blackfire, Tideways, New Relic) loads into Cairo as any
extension does: on the [native image or the glibc binary](extensions.md),
in its thread-safe (ZTS) build. This page says what such an extension needs
from Cairo, and how to set up Datadog's tracer in each
[mode](modes.md).

Cairo has traces of its own too: [`$app->tracing()`](observability.md#tracing)
sends a span for every request with OTLP, with no extension, and a Datadog
Agent [takes OTLP](https://docs.datadoghq.com/opentelemetry/otlp_ingest_in_the_agent/).
That is the lighter way when a span for each request is all you need. The
extension adds the spans inside PHP: each query, each HTTP call, the
framework's steps.

## The reserved pointers

PHP has six "reserved pointers" for the whole process. An extension that
keeps something of its own for each fiber or each function asks PHP for one
as it starts, and tracers do. opcache has one. Cairo up to 0.16.0 had five,
so none was left, and Datadog's tracer could not run with tracing on.

Cairo now has one, whatever it keeps for a fiber itself, and four are left
for the extensions you load. There is nothing to set. `cairo version` says
which Cairo a binary is: this needs 0.16.1 or newer.

## Datadog's tracer

Checked with `ddtrace` 1.27.2 on PHP 8.4, with tracing on, against a local
agent that recorded what it was sent.

### Classic mode: nothing to set

In [classic mode](classic.md) each request is a PHP request, which is what
the tracer expects. A request to a script arrives as it does under PHP-FPM:
a trace named `web.request` with the resource `GET /index.php`, the URL and
the status, and the spans of PDO and the rest below it.

A request to a route that `server.php` declares has its trace too, with
the status and without the URL: PHP did not read that request itself. A few
traces with no URL come at the start: the PHP requests in which the threads
boot.

### Fiber and isolated mode: two settings and a span for each request

In fiber and isolated mode one PHP request serves every request of its
thread. The tracer makes its root span for a PHP request, so with its
defaults the root span is the thread's: the spans of all requests pile up
below it and are sent when the thread ends. Tell it not to make that span,
and to send a trace when its own root closes, which is what Datadog
documents for
[long-running scripts](https://docs.datadoghq.com/tracing/guide/trace-php-cli-scripts/):

```ini
; php.ini
datadog.trace.generate_root_span = 0
datadog.trace.auto_flush_enabled = 1
```

Then start a span for each request yourself, around the handler:

```php
function traced(callable $handler): Closure
{
    return static function (Request $req, Context $ctx) use ($handler): Response {
        $span = \DDTrace\start_span();
        $span->name = 'web.request';
        $span->resource = $req->method() . ' ' . $req->path();
        try {
            return $handler($req, $ctx);
        } finally {
            \DDTrace\close_span();
        }
    };
}

$http->get('/orders/{id}', traced(fn (Request $req, Context $ctx): Response => /* ... */));
```

In a framework that is one middleware. With that, 11 requests, 10 of them
at once on 2 threads, arrived as 11 traces, each with its own `web.request`
and its own PDO spans below it: the tracer keeps its open spans for each
fiber, so requests that wait side by side on a thread do not mix.

A task of [`async()`](concurrency.md) runs in another fiber, which the
tracer does not tie to the request's span by itself. Hand the span over at
the start of the task:

```php
$span = \DDTrace\active_span();
$task = async(function () use ($span) {
    \DDTrace\switch_stack($span);   // this fiber's spans belong to the request's trace
    \DDTrace\create_stack();
    // ...
});
```

With that the spans of both tasks of a request came below its
`web.request`, in the same trace.

### What is not known yet

- The tracer's own span for `curl_exec()` came for few of the calls (3 of
  33 in fiber mode, one of three in a classic request). PDO's spans all
  came. Not looked into.
- Datadog's profiler and its application security module were not run.
- A request that is [stopped at its deadline](context.md) runs no
  `finally`: its span stays open in a fiber that the next request may
  reuse. Give such a route a deadline it does not reach, or close what is
  open at the start of the next span.

## Other extensions

Xdebug, Blackfire, Tideways and New Relic's agent were not run on Cairo.
What they share with Datadog's tracer: they need their ZTS build, a
reserved pointer (which they now get), and in fiber and isolated mode they
see one PHP request for the life of a thread, so what they report "for a
request" is the thread's unless the extension has a way to mark a request
by hand. Classic mode is where they see what they see under PHP-FPM.
An extension that keeps its state for a fiber wrong shows as spans of one
request under another's: check that first, with a few requests at once.

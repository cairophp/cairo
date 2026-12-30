# Datadog and other tracing extensions

A tracer, a profiler or a debugger that is a PHP extension (Datadog's
`ddtrace`, Xdebug, Blackfire, Tideways, New Relic) loads into Cairo as any
extension does: on the [native image or the glibc binary](extensions.md),
in its thread-safe (ZTS) build. This page says what such an extension needs
from Cairo, and how to set up Datadog's tracer in each
[mode](modes.md).

Cairo has traces of its own too:
[`Config::tracing()`](observability.md#tracing) sends a span for every request
with OTLP, with no extension, and a Datadog Agent [takes
OTLP](https://docs.datadoghq.com/opentelemetry/otlp_ingest_in_the_agent/).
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

Checked with `ddtrace` 1.27.2 on PHP 8.3, 8.4 and 8.5, with tracing on, against a local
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

### Fiber and isolated mode: nothing to write

In fiber and isolated mode one PHP request serves every request of its
thread. The tracer makes its root span for a PHP request, so by itself the
root span would be the thread's, and each span of a request a trace of its
own. Cairo opens the root span of each HTTP request, gRPC call and call of
a handler from Go itself where the extension is loaded. It needs Cairo 0.18 or newer.

What arrives for a request:

- a trace of its own, with `web.request` as its root span, the route as it
  was declared as its resource (`GET /orders/{id}`, never the path), the
  method, the path and the status;
- the spans the tracer makes inside PHP below it: queries, Redis commands,
  HTTP calls, a framework's steps;
- the spans of the tasks the request starts with
  [`go()` or `async()`](concurrency.md), in the same trace;
- a trace that the caller began, continued: Cairo hands the request's
  headers to the tracer (below).

A gRPC call has the same, with `grpc.server` as its root span, the service
and the method as its resource (`helloworld.Greeter/SayHello`) and the
call's status code (`rpc.grpc.status_code`). A call that fails is marked as
an error, with its code and the message its caller got. A handler of
[`Cairo\handle()`](native-functions.md) that Go calls with `cairo.Call()`
has `cairo.handler` as its root span and the handler's name as its
resource; one that throws is marked as an error, with the kind and the
message that Go gets.

Checked with 6 requests at once on a Laravel app with Datadog's Laravel
integration, each with three tasks that read Redis: 6 traces and 185
spans, none outside its request's trace. The integration names the
resource by Laravel's route on the same root span. The tracer keeps its
open spans for each fiber, so requests that wait side by side on a thread
do not mix.

Two settings are worth having in `php.ini`, which is what Datadog
documents for
[long-running scripts](https://docs.datadoghq.com/tracing/guide/trace-php-cli-scripts/):

```ini
; php.ini
datadog.trace.generate_root_span = 0
datadog.trace.auto_flush_enabled = 1
```

Cairo sets both as a thread starts, so traces arrive without them. But by
then the tracer has made a root span for the thread's own PHP request,
which arrives as one stray trace for each thread.

Do not open a span for each request yourself, in a handler, a middleware
or a listener: an older Cairo needed that, and now it would sit below
Cairo's. Nothing is needed in a task either.

### What the tracer does not see

- A span that one of the tracer's integrations makes (a query, a Redis
  command, `curl_exec()`, a controller) is skipped while the same function
  is running in another fiber of the thread: the tracer's guard against
  tracing a function inside itself is the thread's, not the fiber's. Of 6
  calls that overlapped, one span arrived. So under load a trace has some
  of its queries and not all. A span you make yourself with
  `\DDTrace\install_hook()` or `\DDTrace\start_span()` always arrives.
- What a thread does before its first request (the app's boot, a warm-up)
  is outside every request, so each top-level span there is a small trace
  of its own, once for each thread.
- A trace that a gRPC client began is not continued: the call's metadata
  does not reach PHP. A call of a handler from Go starts a trace too.
- Datadog's profiler and its application security module were not run.

### A span of your own

For what Cairo opens no root span for, or a step you want to see:

```php
$span = \DDTrace\start_span();
$span->name = 'orders.reprice';
try {
    // ...
} finally {
    \DDTrace\close_span();
}
```

### Trace headers that a client sends

The tracer reads a request's `x-datadog-*`, `traceparent`, `tracestate` and
`baggage` headers as they arrive, as it does under PHP-FPM: a client can
choose the trace id, ask for its request to be sampled and add baggage to
the trace. That reaches the traces and the Datadog bill, nothing else of the
request. Where those headers should come only from your own services, take
them off at the proxy in front of Cairo. With nginx:

```nginx
location / {
    proxy_set_header x-datadog-trace-id "";
    proxy_set_header x-datadog-parent-id "";
    proxy_set_header x-datadog-origin "";
    proxy_set_header x-datadog-sampling-priority "";
    proxy_set_header x-datadog-tags "";
    proxy_set_header traceparent "";
    proxy_set_header tracestate "";
    proxy_set_header baggage "";
    proxy_pass http://127.0.0.1:8080;
}
```

With Caddy:

```caddyfile
reverse_proxy 127.0.0.1:8080 {
    header_up -x-datadog-*
    header_up -traceparent
    header_up -tracestate
    header_up -baggage
}
```

Cairo's own tracing ([`Config::tracing()`](observability.md)) does not let a
caller decide whether a trace is recorded, and takes no baggage in.

## Other extensions

Xdebug, Blackfire, Tideways and New Relic's agent were not run on Cairo.
What they share with Datadog's tracer: they need their ZTS build, a
reserved pointer (which they now get), and in fiber and isolated mode they
see one PHP request for the life of a thread, so what they report "for a
request" is the thread's unless the extension has a way to mark a request
by hand. Classic mode is where they see what they see under PHP-FPM.
An extension that keeps its state for a fiber wrong shows as spans of one
request under another's: check that first, with a few requests at once.

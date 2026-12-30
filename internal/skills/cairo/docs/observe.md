# Watch it: metrics, slow requests and traces

A server in production needs to answer three questions: is it up, how is it
doing, and where did a slow request spend its time. Cairo answers all three
from Go, with a line each in `server.php` and no code in your handlers. You
will add metrics and probes, have the log name slow and heavy requests,
catch a request that holds its thread, and send traces to Jaeger.

**You need:** Cairo ([Your first app](first-app.md) installs it), and for
the traces, Docker.

## 1. An app with something to find

```php
<?php // server.php
use Cairo\Config;
use Cairo\Context;
use Cairo\Http\{Request, Response, Server};
use Cairo\Middleware;
use function Cairo\go;

Config::slowRequests(0.25);   // log requests over 250 ms, with where the time went
Config::heavyRoutes(0.05);   // name routes that run PHP for 50 ms without a pause
Config::tracing(service: 'shop', sample: 1.0);
Config::detectBlocking(0.1);            // development: a stack for a request that holds its thread

$http = new Server(':8080');
$http->use(Middleware::requestId())
     ->use(Middleware::accessLog())
     ->use(Middleware::timeout(5));

$http->get('/', fn (): Response => Response::text("ok\n"));

// Stands in for a slow service somewhere else.
$http->get('/upstream', function (): Response {
    usleep(300_000);
    return Response::json(['temp' => 21]);
});

$http->get('/weather', function (Request $req, Context $ctx): Response {
    $curl = curl_init('http://127.0.0.1:8080/upstream');
    curl_setopt_array($curl, [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT => 2,
        CURLOPT_HTTPHEADER => ['traceparent: ' . $ctx->value('traceparent')],   // the trace goes on
    ]);
    $body = curl_exec($curl);
    return Response::json(['weather' => json_decode((string) $body, true)]);
});

$http->get('/report', function (): Response {
    $sum = 0;
    for ($i = 0; $i < 40_000_000; $i++) {   // CPU work that never waits
        $sum += $i % 7;
    }
    return Response::json(['sum' => $sum]);
});

$ops = new Server('127.0.0.1:9100');
$ops->metrics()->health();   // for the monitoring only

go(fn () => $ops->serve());
$http->serve();
```

Three routes, three kinds of trouble: `/weather` waits on a slow service,
`/report` computes for a third of a second, `/` is fast. The second server,
on `127.0.0.1:9100`, is where the monitoring looks: it is never the public
port, because the metrics name your routes and their traffic.

## 2. The log names slow and heavy requests

Start it on one thread, so the trouble shows, and call each route:

```sh
cairo run --threads 1 server.php
curl localhost:8080/weather
curl localhost:8080/report & curl localhost:8080/
```

```
level=WARN msg="slow request" route="GET /weather" ms=301 php_ms=0 longest_run_ms=0 http="2 in 300ms"
level=INFO msg="cairo: blocking: request 4 kept its PHP thread busy for 110ms; other requests on the thread waited. At:
  /app/server.php:40 in {closure}()"
level=WARN msg="slow request" route="GET /report" ms=339 php_ms=339 longest_run_ms=339
level=WARN msg="heavy route: move its CPU work to offload()" route="GET /report" longest_run_ms=339
level=WARN msg="slow request" route="GET /" ms=318 php_ms=318 longest_run_ms=0
```

Read them like this:

- **`/weather` waited, and that is fine.** `php_ms=0`: its 301 ms were spent
  in curl (`http="2 in 300ms"`), and while it waited, the thread served
  other requests. A slow service makes this request slow, and only this one.
- **`/report` held the thread.** `longest_run_ms=339`: one stretch of PHP
  with no wait in it. The blocking detector gave the line of code, and
  heavy routes named the route.
- **`/` paid for it.** It needs a millisecond, yet took 318 ms, all of it
  `php_ms` with no PHP of its own to run: it was queued behind `/report` on
  the same thread.

The fix for `/report` is to move its work to an offload thread, which
[Move CPU work off the request](offload-work.md) does step by step. The
request thread then serves `/` while the report is computed.

Each line costs two clock reads per wait, and the routes are their patterns
(`/orders/{id}`), never the paths a client sent. Keep `slowRequests()` and
`heavyRoutes()` on in production. `detectBlocking()` is for development and
load tests: it interrupts the thread to take the stack.

The access log (`Middleware::accessLog()`) writes one line per request,
with its `request_id`, which `requestId()` also sends back in
`X-Request-Id`: quote it in an error page, and you find the request in the
log. It costs about 6 µs a request; if your proxy already logs requests,
leave it out.

## 3. Metrics for Prometheus

```sh
curl -s localhost:9100/metrics | grep -E '^cairo_(http_request_duration_seconds_count|php_)'
```

```
cairo_http_request_duration_seconds_count{method="GET",route="/",status="200"} 1
cairo_http_request_duration_seconds_count{method="GET",route="/report",status="200"} 1
cairo_http_request_duration_seconds_count{method="GET",route="/upstream",status="200"} 1
cairo_http_request_duration_seconds_count{method="GET",route="/weather",status="200"} 1
cairo_php_requests_in_flight 0
cairo_php_thread_recycles_total 0
cairo_php_thread_restarts_total 0
cairo_php_threads{pool="offload"} 4
cairo_php_threads{pool="request"} 1
cairo_php_threads_busy 0
```

One histogram per route gives the rate, the errors and the latency. The
queries to start a dashboard with:

```promql
sum by (route) (rate(cairo_http_request_duration_seconds_count[1m]))      # requests per second
histogram_quantile(0.99, sum by (le, route) (rate(cairo_http_request_duration_seconds_bucket[5m])))   # p99
sum(rate(cairo_http_request_duration_seconds_count{status=~"5.."}[5m]))
  / sum(rate(cairo_http_request_duration_seconds_count[5m]))              # share of errors
cairo_php_threads_busy / ignoring(pool) cairo_php_threads{pool="request"} # how busy PHP is
```

What to alert on:

| Signal | What it means |
|---|---|
| p99 of a route rises, `cairo_php_threads_busy` stays low | the route waits longer on something: the slow request log says on what |
| `cairo_php_threads_busy` stays near the thread count | the CPU is the limit, or something blocks: heavy routes and the blocking detector find it |
| `cairo_php_thread_restarts_total` rises | a fatal error ended a thread ([Thread supervision](supervision.md)) |
| `cairo_php_requests_in_flight` grows without end | requests come faster than they finish |

## 4. Probes for the orchestrator

```sh
curl -i localhost:9100/healthz     # 200 while the process serves: the liveness probe
curl -i localhost:9100/readyz      # 200 while it takes requests: the readiness probe
```

Both answer from Go, so they answer while every PHP thread is busy. On
`SIGTERM`, `/readyz` turns to 503; with `--drain 5s` the process keeps
serving for those 5 seconds, so the load balancer stops sending before the
connections close ([Ship it](production.md#5-deploys-that-drop-nothing)).

```yaml
# Kubernetes
livenessProbe:
  httpGet: { path: /healthz, port: 9100 }
readinessProbe:
  httpGet: { path: /readyz, port: 9100 }
  periodSeconds: 2
```

The probes say the process is up, not that the database is. For that,
declare a route of your own that checks it.

## 5. Traces in Jaeger

`tracing()` makes every request a span and sends the spans to a collector
over OTLP. Jaeger takes them directly:

```sh
docker run --rm -d --name jaeger -p 16686:16686 -p 4318:4318 jaegertracing/jaeger:latest
OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318 cairo run server.php
curl localhost:8080/weather
```

Open `http://localhost:16686`, pick the service `shop`: the trace of
`GET /weather` holds the span of `GET /upstream`, because the handler
passed its `traceparent` to curl. Calls through `Cairo\Grpc\Client` carry
the trace by themselves. An app with OpenTelemetry's PHP SDK needs nothing
either: its spans hang under Cairo's.

`sample: 1.0` records every trace, right for trying it. In production
record a share (`sample: 0.1`): a recorded span costs about 15 µs of CPU,
one that is not about 7 µs. A token for a hosted collector goes in
`OTEL_EXPORTER_OTLP_HEADERS`, never in `server.php`. A collector that is
down is logged and never holds a request up.

## Where to go next

- Fix what you found: [Move CPU work off the request](offload-work.md),
  [Call several services at once](parallel-calls.md).
- The details: [Metrics, health probes and tracing](observability.md),
  [Slow request log](slow-requests.md), [Heavy routes](heavy-routes.md),
  [Finding blocking code](blocking.md), [Middleware](middleware.md).

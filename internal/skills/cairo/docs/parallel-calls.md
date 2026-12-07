# Call several services at once

A page that needs a profile, a list of orders and some recommendations
usually asks for them one after another, and its time is the sum of the
three. You will build such an endpoint, then make the three calls run at
the same time with `Cairo\async()` and `await()`, give the optional one a
budget of its own, and keep the page up when a service fails.

**You need:** Cairo ([Your first app](first-app.md) installs it). The
"services" are routes of the same app that wait on purpose, so nothing else
is needed.

## 1. Three slow services, and a page that calls them

```php
<?php // server.php
use Cairo\{App, Context};
use Cairo\Http\{Request, Response};

require __DIR__ . '/src/fetch.php';

$app = new App();
$http = $app->http(':8080');

// Stand-ins for other services: each waits as long as ?ms says.
$http->get('/fake/{what}', function (Request $req): Response {
    usleep(1000 * (int) ($req->query('ms') ?? 100));
    return Response::json(['what' => $req->param('what')]);
});

$http->get('/dashboard', function (): Response {
    $start = microtime(true);
    $profile = fetchJson('http://127.0.0.1:8080/fake/profile?ms=300');
    $orders = fetchJson('http://127.0.0.1:8080/fake/orders?ms=300');
    $recommended = fetchJson('http://127.0.0.1:8080/fake/recommended?ms=300');
    return Response::json([
        'profile' => $profile, 'orders' => $orders, 'recommended' => $recommended,
        'took_ms' => (int) ((microtime(true) - $start) * 1000),
    ]);
});

return $app;
```

The HTTP calls are plain curl, in a function of their own:

```php
<?php // src/fetch.php
/** GETs a URL and decodes its JSON, or throws. */
function fetchJson(string $url, float $timeout = 5.0): array
{
    $ch = curl_init($url);
    curl_setopt_array($ch, [
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT_MS => (int) ($timeout * 1000),
    ]);
    $body = curl_exec($ch);
    $status = curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    if ($body === false || $status !== 200) {
        throw new RuntimeException("GET $url failed: " . ($body === false ? curl_error($ch) : "status $status"));
    }
    return json_decode($body, true, flags: JSON_THROW_ON_ERROR);
}
```

```sh
cairo serve server.php
curl localhost:8080/dashboard        # "took_ms": 900 or a little more
```

Three calls of 300 ms, one after the other: 900 ms. Each curl call waits
without holding the PHP thread (other requests run meanwhile), but this
request still waits for each in turn.

## 2. Run them at the same time

`Cairo\async($fn)` starts `$fn` in a new fiber of the same request and
returns a `Task` at once. `await($task)` waits for its result, and
`all([...])` waits for several, keeping their keys:

```php
<?php // server.php
use Cairo\{App, Context};
use Cairo\Http\{Request, Response};
use function Cairo\{async, await, all};

require __DIR__ . '/src/fetch.php';

$app = new App();
$http = $app->http(':8080');

$http->get('/fake/{what}', function (Request $req): Response {
    usleep(1000 * (int) ($req->query('ms') ?? 100));
    return Response::json(['what' => $req->param('what')]);
});

$http->get('/dashboard', function (): Response {
    $start = microtime(true);
    $results = await(all([
        'profile' => async(fn () => fetchJson('http://127.0.0.1:8080/fake/profile?ms=300')),
        'orders' => async(fn () => fetchJson('http://127.0.0.1:8080/fake/orders?ms=300')),
        'recommended' => async(fn () => fetchJson('http://127.0.0.1:8080/fake/recommended?ms=300')),
    ]));
    return Response::json($results + ['took_ms' => (int) ((microtime(true) - $start) * 1000)]);
});

return $app;
```

```sh
curl localhost:8080/dashboard        # "took_ms": about 300
```

The three waits overlap: the page takes as long as its slowest call. This
works the same in every mode, isolated and classic included, and for every
wait Cairo hooks: PDO queries (one connection per task: take them from a
[pool](rest-api.md)), curl, `file_get_contents()` on a URL, sockets, the
gRPC client and `Cairo\sleep()`.

Tasks run on the request's own PHP thread, so they cost a fiber each (a few
microseconds), not a thread or a process. They share the request's
variables only through what you pass them: a closure's `use`, its return
value.

## 3. A budget for the optional part

The recommendations are nice to have. If they take longer than 200 ms, the
page should go without them. Give that call a context with its own
deadline:

```php
$http->get('/dashboard', function (Request $req, Context $ctx): Response {
    $start = microtime(true);

    $profile = async(fn () => fetchJson('http://127.0.0.1:8080/fake/profile?ms=300'));
    $orders = async(fn () => fetchJson('http://127.0.0.1:8080/fake/orders?ms=300'));
    $recommended = $ctx->withTimeout(0.2)->run(
        fn () => async(fn () => fetchJson('http://127.0.0.1:8080/fake/recommended?ms=500')),
    );

    try {
        $suggestions = await($recommended);
    } catch (Context\DeadlineExceeded) {
        $suggestions = [];                 // gave up after 200 ms
    }

    return Response::json([
        'profile' => await($profile),
        'orders' => await($orders),
        'recommended' => $suggestions,
        'took_ms' => (int) ((microtime(true) - $start) * 1000),
    ]);
});
```

`withTimeout(0.2)` makes a child of the request's context that ends after
0.2 s; `run()` makes it current while its callback runs, so the task that
starts there inherits it. When it ends, the curl call that waits under it
stops at once and throws `Context\DeadlineExceeded`. The request itself
goes on. `withCancel()` works the same way and ends when you call
`cancel()`.

## 4. When a service fails

`all()` waits for every task and then throws the first exception one of
them threw, so one failed call fails the page. When a part may fail, await
it alone and decide:

```php
$orders = async(fn () => fetchJson('http://127.0.0.1:8080/fake/orders?ms=300'));
// ...
try {
    $orderList = await($orders);
} catch (RuntimeException $e) {
    error_log("orders: {$e->getMessage()}");     // your log, not the client's
    $orderList = null;                           // the page shows "orders unavailable"
}
```

Errors reach the client only as you choose: an exception that leaves the
handler becomes a plain 500, with its message and trace in the server log.

## 5. A deadline over the whole request

Give the server a deadline so that no request outlives it, however many
tasks it starts:

```php
use Cairo\Middleware;

$http->use(Middleware::timeout(2));
```

At two seconds every task of the request still waiting throws, and the
client gets a 504. A task that never waits (a long loop) is stopped too.

## What you built, and where to go next

An endpoint whose time is that of its slowest required call, with an
optional part that gives up on time and a failure that degrades the page
instead of breaking it.

- Work that needs the CPU, not the network, goes elsewhere:
  [Move CPU work off the request](offload-work.md).
- Pass values between tasks as they come, with channels and `select()`:
  [Concurrency API](concurrency.md).
- The details: [Context and deadlines](context.md),
  [Runtime hooks](runtime-hooks.md) (which waits overlap).

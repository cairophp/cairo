# Concurrency in each mode

Cairo runs PHP in five ways. In every one of them a request (or a script)
can run work at the same time with the [concurrency API](concurrency.md):
`Cairo\async()`, `await()` and `all()`, channels and `select()`,
[contexts with deadlines](context.md) and `offload()`. What changes from one
mode to the next is how requests share a PHP thread.

| Mode | How it starts | Requests on a thread at once | Inside one request | Made for |
|---|---|---|---|---|
| [Fibers](modes.md#fiber-mode) (the default) | `cairo serve server.php` | many, a fiber each | `async()` tasks run in fibers | apps that keep no request state in globals or statics |
| [Isolated](modes.md#isolated-mode) | `->concurrency('isolated')` | one | the same | Laravel through Octane, apps with globals |
| [Classic](modes.md#classic-mode) | `->concurrency('classic')` and `scripts()` | one, in a new PHP request | the same; the script itself runs on the thread's stack | WordPress and other script apps |
| [No declaration](modes.md#no-declaration) | `cairo serve public/` | one, PHP's own SAPI request | the same as classic | a folder or a front controller, as under PHP-FPM |
| [`cairo php`](modes.md#cairo-php) | `cairo php script.php` | the script is the thread's one request | the script is the first fiber | commands, workers, scripts |

In every mode, a wait that Cairo hooks (`sleep()`, PDO MySQL and
PostgreSQL, curl, streams, the `Cairo\` clients) suspends only the fiber
that waits. Fiber mode uses that between requests; every mode uses it
between the tasks of one request.

What a wait does to a thread, and what happens when one blocks instead, is
shown step by step in [Blocking, in pictures](blocking-in-pictures.md).

## Fiber mode

One thread holds many requests. Each starts in a fiber of its own, and
when its handler waits, only that fiber suspends: the thread runs the next
request meanwhile. This is why one PHP thread can hold thousands of
requests that wait on databases and APIs. Code must keep its request state
on the `Request`, in [Context values](context-values.md) or in
[request-local statics](request-local.md), because other requests run on
the same thread. A request that computes instead of waiting gives way to
them every 5 ms ([time slices](time-slices.md)).

What PHP keeps once for a thread follows from that:

- An output buffer (`ob_start()`) belongs to the request that opened it,
  and inside a request to the `async()` task that did. A request that waits
  with a buffer open keeps its own output, and a buffer it leaves open is
  dropped when it ends. A fiber the app makes itself (`new Fiber`) writes
  into the buffers of the code that resumed it, as under PHP.
- `session_start()` throws an `Error`: PHP has one session for a thread,
  which its requests would share. Keep an app with PHP's sessions in
  [isolated mode](isolated-mode.md).
- `set_time_limit()` returns false and changes nothing: PHP's timer would
  stop whichever request runs when it goes off. Use
  [`Middleware::timeout()`](middleware.md).
- `ini_set()`, `date_default_timezone_set()` and `setlocale()` change the
  thread, for every request on it. Set them in `server.php`.
- The superglobals are not filled, and `filter_input()` finds no input:
  read a request from its `Request`.

**Illustration: Fiber mode: many requests on one thread.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
$app = new Cairo\App();
$app->threads(1);                // one PHP thread

$http = $app->http(':8080');
$http->get('/order/{id}', function (Request $r) {
    $q = db()->prepare(ORDER_SQL);
    $q->execute([$r->param('id')]);  // 50 ms
    return Response::json($q->fetch());
});
return $app;
```

1. Three requests arrive at once. Go accepts them and hands all three to thread 1: in fiber mode one thread takes many requests.
2. A starts in a fiber of its own and sends its query to MySQL.
3. The query waits on a socket, so only A's fiber suspends. The thread watches that socket in its own epoll and starts B about a microsecond later.
4. B parks on its query too, and C starts. Each request uses the thread for microseconds; the waiting costs it nothing.
5. All three wait at the same time. With nothing to run, the thread sleeps until a socket is ready or Go has work for it.
6. A's rows arrive after 50 ms. The epoll wakes A's fiber, which builds its answer.
7. A's answer goes back to Go, and B and C wake the same way.
8. Three requests took one wait, not three. With one thread, 50 requests that each wait 1 s finish in about 1 s.

## Isolated mode

A thread runs one request at a time, and the requests that find every
thread busy wait in Go, in one queue ([overload](overload.md) says in which
order). The superglobals
are filled, `echo` and `header()` are the answer, and after each request
Cairo clears them and runs your resets. Inside a request, `async()` tasks
still run in fibers of that request, so their waits overlap. See
[Isolated mode](isolated-mode.md).

**Illustration: Isolated mode: one request per thread, parallel tasks inside it.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
$app = new Cairo\App();
$app->concurrency('isolated')->threads(2);

$http = $app->http(':8080');
$http->get('/home', function () {
    $id = (int) $_GET['user'];
    [$user, $feed] = await(all([
        async(fn () => loadUser($id)),
        async(fn () => loadFeed($id)),
    ]));
    echo json_encode([$user, $feed]);
});
return $app;
```

1. Three requests arrive and there are two threads. In isolated mode a thread runs one request at a time.
2. A starts on thread 1 and B on thread 2. C waits in Go's first-in, first-out queue, so a slow request never holds it while another thread is free.
3. Inside A, `async()` starts two fibers on thread 1, and A's own fiber waits for both.
4. Both queries wait at the same time, on thread 1's epoll. The request takes one wait instead of two.
5. Both results are in. A's fiber resumes and echoes its answer: `$_GET`, `echo` and `header()` work as in classic PHP.
6. A is answered. Cairo clears the superglobals and calls what `resetAfterRequest()` names, so the next request starts clean.
7. C goes to thread 1, the first thread that is free. Requests run in parallel across threads, and tasks in parallel within a request.

## Classic mode

Every request is a new PHP request, as under PHP-FPM: the script loads the
app's files, and its globals, functions and constants are its own. The
script runs on its thread's own stack, not in a fiber, so its own waits
hold the thread as they would hold a PHP-FPM worker. Its `async()` tasks run
in fibers of the request, and `await()` lets their waits overlap. See
[Classic mode](classic.md).

**Illustration: Classic mode: a fresh PHP request for every request.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
$app = (new Cairo\App())
    ->concurrency('classic')
    ->threads(2);
$app->http(':8080')->scripts(__DIR__ . '/public');
return $app;
```

`public/report.php`:

```php
<?php
use function Cairo\{async, await, all};

$orders = async(fn () => count_rows('orders'));
$refunds = async(fn () => count_rows('refunds'));
echo json_encode(await(all([$orders, $refunds])));
```

1. Requests arrive. Go matches each path to a script under `public/`, as nginx's `try_files` does for PHP-FPM.
2. Each thread starts a new PHP request for its script, as a PHP-FPM worker does: the script loads its files, and its globals are its own.
3. The script runs on the thread's own stack, not in a fiber. `async()` starts two fibers of this request, and their queries go out at once.
4. `await()` lets the two fibers wait together on the thread's epoll. A query outside `async()` would hold the thread, as it holds a PHP-FPM worker.
5. Both counts arrive after one wait, and the script echoes its answer.
6. The PHP request ends and frees all it made. The next request on thread 1 starts from nothing again.

## No declaration

A folder, or a PHP file that declares no `Cairo\App`, is served as nginx and
PHP-FPM serve it: `cairo serve public/`. Each request is PHP's own SAPI
request, with no Cairo PHP code around the script, and Cairo's concurrency
functions are there from its first line. See
[Serving with no declaration](classic.md#serving-with-no-declaration).

**Illustration: No declaration: a folder served as PHP-FPM serves it.** On the site this is animated; these are its code and its steps.

`terminal`:

```sh
cairo serve public/ --threads 2
```

`public/index.php`:

```php
<?php
use function Cairo\{async, await, all};

$prices = async(fn () => fetch_prices());
$stock = async(fn () => fetch_stock());
[$p, $s] = await(all([$prices, $stock]));
render('home', ['prices' => $p, 'stock' => $s]);
```

1. `cairo serve` finds no `Cairo\App` in `public/`, so it serves the folder the way nginx and PHP-FPM do. There is nothing to declare.
2. Each request is PHP's own SAPI request. PHP itself fills `$_GET`, `$_POST`, `$_COOKIE` and `$_FILES`, and runs `index.php` with no Cairo PHP code around it.
3. Cairo's concurrency functions are there before the script runs. `async()` starts a fiber for each call.
4. `await()` lets both calls wait at the same time. The rest of Cairo's runtime loads only if the script uses it.
5. Both answers are in after one wait, and the page renders.
6. The answer goes out through Go and the PHP request ends. Every request behaves the same: nothing carries over to the next.

## `cairo php`

The binary is also PHP's command line. A script is the one request of one
PHP thread, and it runs as the first fiber of the scheduler, so its
`async()` tasks overlap their waits. While the script is the only fiber, a
wait uses the thread as under `php`, so a command that starts no task pays
nothing. See [PHP command line](cli.md).

**Illustration: cairo php: a script under the scheduler.** On the site this is animated; these are its code and its steps.

`terminal`:

```sh
cairo php report.php
```

`report.php`:

```php
<?php
use function Cairo\{async, await, all};

$tasks = [
    async(fn () => count_rows('orders')),
    async(fn () => count_rows('invoices')),
    async(fn () => count_rows('refunds')),
];
print_r(await(all($tasks)));   // ≈ 1 s, not 3
```

1. `cairo php` starts one PHP thread and no server. The script runs as the first fiber of Cairo's scheduler.
2. While the script is the only fiber, a wait blocks the thread as under `php`: a script that starts no task pays nothing.
3. Each `async()` starts another fiber on the same thread.
4. `await()` parks the script's fiber, and the three queries wait on the thread's epoll at the same time.
5. The three counts arrive together: three one-second queries take about one second.
6. The script prints and ends, and so does the command. A task nobody awaited would be canceled here.

## The same checks in every mode

This function runs as a route in fiber, isolated and classic mode, as a
script of a folder served with no declaration, and with `cairo php`:

```php
use Cairo\{Channel, Context};
use function Cairo\{async, await, all, sleep, select, offload};

$tasks = [async(fn () => sleep(0.2)), async(fn () => sleep(0.2)), async(fn () => sleep(0.2))];
foreach ($tasks as $task) { await($task); }                        // 200 ms in all

await(all([async(fn () => \usleep(200000)), async(fn () => \usleep(200000))]));

[$key] = select(['never' => new Channel()], 0.05);                 // null after 50 ms

try {
    Context::current()->withTimeout(0.05)->run(fn () => sleep(1));
} catch (Context\DeadlineExceeded $e) {
    // after 50 ms
}

$hash = offload('hash', 'sha256', 'cairo');
```

In each of the five, on Cairo 0.8.1 with PHP 8.6:

| Check | Result |
|---|---|
| three `Cairo\sleep(0.2)` in `async()` tasks | 200 ms |
| two `usleep(200000)` under `all()` | 200 ms |
| two PDO MySQL `SELECT SLEEP(0.2)`, a connection each | 202 ms |
| a `Channel` between a task and its reader | 1, 2, 3 |
| `select()` on a channel nobody sends to, with a 0.05 s timeout | `null` after 50 ms |
| `withTimeout(0.05)` around `sleep(1)` | `Context\DeadlineExceeded` |
| `offload('hash', ...)` | the hash; in place for `cairo php`, whose one thread has no offload pool |

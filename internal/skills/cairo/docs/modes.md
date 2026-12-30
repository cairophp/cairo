# Concurrency in each mode

Cairo runs PHP in five ways. In every one of them a request (or a script)
can run work at the same time with the [concurrency API](concurrency.md):
`Cairo\go()`, `async()` and `await()`, channels and `select()`,
[contexts with deadlines](context.md) and `offload()`. What changes from one
mode to the next is how requests share a PHP thread.

| Mode | How it starts | Requests on a thread at once | Inside one request | Made for |
|---|---|---|---|---|
| [Fibers](modes.md#fiber-mode) (the default) | `cairo run server.php` | many, a fiber each | `go()` and `async()` tasks run in fibers | apps that keep no request state in globals or statics |
| [Isolated](modes.md#isolated-mode) | `Config::concurrency('isolated')`, `cairo run --mode isolated` | one | the same | Laravel through Octane, apps with globals |
| [Classic](modes.md#classic-mode) | `Config::concurrency('classic')` and `scripts()`, `cairo run --mode classic` | one, in a new PHP request | the same; the script itself runs on the thread's stack | WordPress and other script apps |
| [A folder](modes.md#a-folder) | `cairo run public/` | one, PHP's own SAPI request | the same as classic | a folder of scripts or a front controller, as under PHP-FPM |
| [A script](modes.md#a-script) | `cairo run import.php` | none: no server starts | the script is the first fiber | commands, workers, scripts |

`concurrency()` is a setting of the process, also `app.mode` in
[cairo.yml](configuration.md). The mode is how requests are answered: the
program itself always runs in a fiber.

`--mode` chooses it for one run: [Choosing the
mode](programs.md#choosing-the-mode).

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
  with a buffer open keeps its own output. A buffer that a handler leaves
  open is part of its answer when it returns nothing, and is dropped
  otherwise. A fiber the app makes itself (`new Fiber`) writes
  into the buffers of the code that resumed it, as under PHP.
- `set_time_limit()` returns false and changes nothing: PHP's timer would
  stop whichever request runs when it goes off. Use
  [`Middleware::timeout()`](middleware.md).
- `ini_set()`, `date_default_timezone_set()` and `setlocale()` change the
  thread, for every request on it. Set them in the program, before
  `serve()`.
- What a function of PHP's keeps for its next call is the request's own, also
  after a wait (from 0.21): the text that `strtok()` cuts,
  `http_get_last_response_headers()`, the fields that
  `output_add_rewrite_var()` adds to forms, and the seed of `mt_srand()`.
  Before, a request that waited between two such calls could go on with
  another request's. `mb_ereg_search_regs()` and its kin throw a
  `RuntimeException` where another request took their text over: use
  `preg_match_all()`.
- An error handler between `set_error_handler()` and
  `restore_error_handler()` has its own request's errors alone, also where
  the code between them waits (from 0.21). One that a request leaves set
  stays for the thread.
- Your code can wait where PHP calls it: in a `__wakeup()`, in the comparison
  of a `usort()`, in a `__toString()`. Two calls take one request at a time,
  because PHP has one memory for them on a thread: `array_multisort()`, and
  `preg_replace_callback()` with a pattern of 32 groups or more. PHP's own
  waits hold the thread in there, and `Cairo\sleep()` or a channel throws a
  `FiberError`.
- A global variable of your own and a static property are the thread's. The
  superglobals and the session are not: see the next two sections.

**Illustration: Fiber mode: many requests on one thread.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::threads(1);              // one PHP thread

$http = new Server(':8080');
$http->get('/order/{id}', function (Request $r) {
    $q = db()->prepare(ORDER_SQL);
    $q->execute([$r->param('id')]);  // 50 ms
    return Response::json($q->fetch());
});
$http->serve();
```

1. Three requests arrive at once. Go accepts them and hands all three to thread 1: in fiber mode one thread takes many requests.
2. A starts in a fiber of its own and sends its query to MySQL.
3. The query waits on a socket, so only A's fiber suspends. The thread watches that socket in its own epoll and starts B about a microsecond later.
4. B parks on its query too, and C starts. Each request uses the thread for microseconds; the waiting costs it nothing.
5. All three wait at the same time. With nothing to run, the thread sleeps until a socket is ready or Go has work for it.
6. A's rows arrive after 50 ms. The epoll wakes A's fiber, which builds its answer.
7. A's answer goes back to Go, and B and C wake the same way.
8. Three requests took one wait, not three. With one thread, 50 requests that each wait 1 s finish in about 1 s.

### `$_GET`, `echo` and `exit()` in fiber mode

PHP's own way to read a request and to answer it works in every mode (from
0.21; before, fiber mode filled no superglobals and sent no `echo`):

```php
$http->get('/hello', function (): void {
    if (!isset($_GET['name'])) {
        http_response_code(400);
        exit('Who are you?');
    }
    setcookie('seen', '1');
    header('X-Page: hello');
    echo 'Hello, ', htmlspecialchars($_GET['name']);
});
```

Many requests run on one PHP thread, and each has its own of all of these,
also after a wait:

- **To read:** `$_GET`, `$_POST`, `$_FILES`, `$_COOKIE`, `$_REQUEST`,
  `$_SERVER`, `php://input`, `filter_input()` and its kin. What a request
  writes into a superglobal is gone when it ends. `$_SERVER` also has what
  the process's environment and your file put there as the thread started,
  under the request's own keys.
- **To answer:** `echo`, `header()`, `setcookie()`, `http_response_code()`,
  `flush()`, `headers_send()`, `fastcgi_finish_request()`. A handler that
  returns nothing answers with what it echoed. One that returns an answer
  sends that, with the headers and cookies that it set beside it, and what
  it echoed goes to the server's output. A header that the returned
  `Response` names itself counts, and so does its status.
- **`exit()`** ends the request, not the thread. The answer is what was
  echoed until then.

An answer goes whole, with its length, until it is flushed or holds 1 MiB:
from then on it is [streamed](streaming.md#classic-php-echo-flush-and-friends).

A task of `go()` or `async()` reads the superglobals of its request, for as
long as the request runs. What a task echoes is not in the answer: it goes to
the server's output. `exit()` in a task ends the task.

Code that keeps the request in global variables of its own still needs
[isolated](isolated-mode.md) or [classic mode](classic.md).
[`examples/plain-php`](https://github.com/cairophp/cairo/tree/main/examples/plain-php)
is an app that uses each of them, and a session.

### Sessions in fiber mode

PHP's own sessions work in fiber mode too (from 0.21; before,
`session_start()` threw an `Error` there):

```php
$http->get('/visits', function (): void {
    session_start();
    $_SESSION['visits'] = ($_SESSION['visits'] ?? 0) + 1;
    echo 'Visit ', $_SESSION['visits'];
});
```

Each request has a session of its own, also after a wait: `$_SESSION`, the
session's id and cookie, `session_name()` and the `session.*` settings. It is
written and closed before the answer goes, as under PHP-FPM.

- **Two requests of one visitor run one after the other**, as under PHP-FPM:
  the second waits in `session_start()` until the first has written the
  session. It holds no thread meanwhile, so other visitors do not wait. Call
  `session_write_close()` as soon as you are done with the session, and the
  visitor's next request goes on earlier.
- **A save handler and session settings that are set in `server.php` before
  the server starts** are for every request: `session_set_save_handler()`,
  `session_name()`, `ini_set('session.save_path', …)`. What a handler sets is
  for its own request.
- **One task of a request uses the session at a time.** While a task waits in
  a session function, a second task of the request that calls one gets a
  `RuntimeException`. Read the session before you start tasks, and write it
  after you have waited for them.
- **Outside an HTTP request** (in a gRPC method, or in a task that runs on
  after its request) `session_start()` throws an `Error`.
- The wait for a session's file, and those of the `redis` save handler,
  suspend only the fiber. The `memcached` save handler's waits hold the thread.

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
Config::concurrency('isolated');
Config::threads(2);

$http = new Server(':8080');
$http->get('/home', function () {
    $id = (int) $_GET['user'];
    [$user, $feed] = await(all([
        async(fn () => loadUser($id)),
        async(fn () => loadFeed($id)),
    ]));
    echo json_encode([$user, $feed]);
});
$http->serve();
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
Config::concurrency('classic');
Config::threads(2);

$http = new Server(':8080');
$http->scripts(__DIR__ . '/public');
$http->serve();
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

## A folder

`cairo run public/` serves a folder as nginx and PHP-FPM serve it. Each
request is PHP's own SAPI request, with no Cairo PHP code around the script,
and Cairo's concurrency functions are there from its first line. See
[Serving a folder](classic.md#serving-a-folder).

**Illustration: A folder, served as PHP-FPM serves it.** On the site this is animated; these are its code and its steps.

`terminal`:

```sh
cairo run --threads 2 public/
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

1. `cairo run` got a folder, so it serves its scripts the way nginx and PHP-FPM do. There is nothing to declare.
2. Each request is PHP's own SAPI request. PHP itself fills `$_GET`, `$_POST`, `$_COOKIE` and `$_FILES`, and runs `index.php` with no Cairo PHP code around it.
3. Cairo's concurrency functions are there before the script runs. `async()` starts a fiber for each call.
4. `await()` lets both calls wait at the same time. The rest of Cairo's runtime loads only if the script uses it.
5. Both answers are in after one wait, and the page renders.
6. The answer goes out through Go and the PHP request ends. Every request behaves the same: nothing carries over to the next.

## A script

A file that starts no server is a script. It runs once, as the first fiber of
the scheduler on its thread, so its tasks overlap their waits. While the
script is the only fiber, a wait uses the thread as under `php`, so a command
that starts no task pays nothing. See [Programs](programs.md#a-script) and
[PHP command line](cli.md).

**Illustration: cairo run: a script under the scheduler.** On the site this is animated; these are its code and its steps.

`terminal`:

```sh
cairo run report.php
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

1. `cairo run` starts one PHP thread. This file starts no server, so there is none. The script runs as the first fiber of Cairo's scheduler.
2. While the script is the only fiber, a wait blocks the thread as under `php`: a script that starts no task pays nothing.
3. Each `async()` starts another fiber on the same thread.
4. `await()` parks the script's fiber, and the three queries wait on the thread's epoll at the same time.
5. The three counts arrive together: three one-second queries take about one second.
6. The script prints and ends, and so does the command. A task nobody awaited would be canceled here.

## The same checks in every mode

This function runs as a route in fiber, isolated and classic mode, as a
script of a folder, and as a script of its own:

```php
use Cairo\{Channel, Context};
use function Cairo\{all, async, await, offload, select, sleep};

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
| `offload('hash', ...)` | the hash; in place in a script, which has no offload threads |

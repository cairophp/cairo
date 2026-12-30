# Isolated mode

Apps that are a set of scripts, such as WordPress, need a fresh PHP request
for every request instead: see [Classic mode](classic.md).

Apps that keep request state in globals or singletons (many Laravel and
Symfony apps, most legacy code) can run with one request per PHP thread at a
time:

```php
Config::concurrency('isolated');
Config::resetAfterRequest($container->get(CurrentUser::class), fn () => Cache::flushLocal());

$http->get('/legacy', function (): void {     // classic PHP works
    header('Content-Type: application/json');
    echo json_encode(['id' => $_GET['id'], 'ip' => $_SERVER['REMOTE_ADDR']]);
});
```

A program that `cairo run` starts can also get the mode from the command
line (from 0.21): `cairo run --mode isolated server.php`, as
[Choosing the mode](programs.md#choosing-the-mode) has it.

In isolated mode Cairo fills `$_GET`, `$_POST` (url-encoded and multipart
forms), `$_FILES`, `$_COOKIE`, `$_SERVER` and `$_REQUEST`; `$_SERVER` has
`HTTPS` for a TLS request alone, `SERVER_PORT`, and `PHP_AUTH_USER` and
`PHP_AUTH_PW` (or `PHP_AUTH_DIGEST`) from an `Authorization` header, and
keeps what the app put there as its thread started (Symfony's runtime and
Dotenv put the app's settings there), under the request's own keys; the
process's environment is in `getenv()` and `$_ENV` (a `putenv()` is the
request's own and is gone when it ends; what `server.php` set as the thread
started is where every request begins: see [Classic mode](classic.md)); `filter_input()`,
`filter_input_array()` and `filter_has_var()` read the same input (php.ini's `filter.default`,
which PHP deprecates, changes none of it: filter each value where it is read); a handler that returns nothing answers with what it
echoed, its `header()` calls and `http_response_code()`. `flush()` sends what
was echoed so far, and `headers_send(103)` and `fastcgi_finish_request()`
work as under other PHP servers: see [Streamed answers](streaming.md). After each request it
clears the superglobals and calls `reset()` on everything given to
`resetAfterRequest()` (any object with a `reset()` method, such as
`Cairo\Resettable` or Symfony's `ResetInterface`, or a callable). Requests that
arrive while every thread is busy wait in one queue, and go to the next
thread that is free, so a slow request never holds up the ones behind it
while another thread is idle. They go in the order they came, until the
server has more of them than it can run: see [overload](overload.md).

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

## What ends with a request

One PHP request serves all the requests of a thread, so what PHP-FPM ends
with each request, Cairo ends itself:

| What a request changed | After the request |
|---|---|
| The superglobals, what `filter_input()` reads, `header()`, the status | cleared |
| The session (`session_start()`, `$_SESSION`) | written and closed before the answer goes, as under PHP-FPM; the next request reads its own cookie |
| `mt_srand()`, `srand()` with a seed | the generator is unseeded again |
| The place of `strtok()`, `http_get_last_response_headers()`, `output_add_rewrite_var()` | forgotten (from 0.21) |
| What PHP remembers of the last file that `is_file()` and its kin looked at | forgotten (from 0.21) |
| `putenv()` | gone ([the environment](request-local.md#the-environment)) |
| An output buffer left open | flushed into the answer |
| `exit()` | ends the request alone (from 0.21; before, the thread started anew) |

PHP's own sessions work as elsewhere: `session_start()` in each request that
uses one, `session.auto_start`, the settings of `php.ini`. A save handler
(`session_set_save_handler()`) stays the thread's once it is set, in
`server.php` or by the first request that needs it. PHP sends the session's
cookie with `header()`, so it reaches the client from a handler that answers
with what it echoed, and, from 0.21, beside an answer that the handler
returns. A framework's own session (Laravel's, Symfony's) puts its cookie on
the response itself.

The session is stored by the time the client has the answer, so the
visitor's next request finds it on whichever thread it lands, also in a
store that locks nothing. A request that is past its deadline or whose
client left still stores its session, and has 5 seconds for it. When the
save handler fails, the log says so and the page goes out. Code that runs
after the answer ([`Context::defer()`](context.md)) can still read
`$_SESSION`; to change it, call `session_start()` again there.

What stays for the thread's next requests is what the app's code set, as a
static property stays: `ini_set()`, `date_default_timezone_set()`,
`setlocale()`, `mb_internal_encoding()`, the working directory, error and
exception handlers, stream wrappers, and functions registered with
`register_shutdown_function()`, which run when the thread ends. A file that
is included once runs once on a thread, so what it sets must last; set these
in `server.php` or the app's bootstrap, not for one request. A request that
does change one (`ini_set('display_errors', '1')` for an admin, say) changes
it for the thread: put it back in a callable given to `resetAfterRequest()`,
or serve an app that needs all of PHP fresh for each request in
[classic mode](classic.md).

`set_time_limit()` and `ini_set('max_execution_time')` return false and
change nothing: PHP's timer belongs to the thread and would stop whichever
request runs when it goes off. A request's deadline is
[`Middleware::timeout()`](middleware.md). `set_time_limit(0)` is accepted,
for code that calls it out of habit.

The thread takes its next request only after the work the request deferred
with [`Context::defer()`](context.md) is done.

## How many threads

A thread runs one request at a time, so `threads()` (or Octane's
`--workers`) is how many requests run at once. Threads that wait for a
database or an HTTP call use no CPU, so an app whose requests mostly wait
wants many of them. An app whose requests mostly compute (a framework's own
work counts) does not: under load a thread that answers takes the next
request at once, every thread stays runnable, and the system shares the CPUs
among them in turns. A request paused halfway then waits for the other
threads' turns, so the slowest requests get slower while the typical one
does not.

Laravel's hello through Octane on 2 CPUs, under load:

| Threads | Requests/s | p50 | p99 |
|---------|------------|-----|-----|
| 8 | 2,025 | 28 ms | 53 ms |
| 40 | 2,004 | 23 ms | 132 ms |

Start with about 4 threads per CPU, raise it while requests wait more than
they compute, and watch the p99 (the [metrics](observability.md) histogram has it) as
you do.

### Many threads, a few of them running

An app can need both: many threads, because some requests wait for a long
time, and few threads at work, because the others compute. `maxRunning()`
(from 0.20) is for that app:

```php
Config::concurrency('isolated');
Config::threads(100);
Config::maxRunning(threads: 4);   // about the number of CPUs
```

In `cairo.yml` it is `limits.max_running`. A request begins only while
fewer than that many threads run one. A thread that waits with its request
(a database, an HTTP call, `sleep()`) gives its place to a request that
waits for one, and goes on at once when its wait is over, whatever runs
then: the number bounds the requests that begin, not the ones that come
back. A call that waits where Cairo does not see it (an extension that is
not on the [non-blocking list](nonblocking.md)) keeps its place meanwhile.

On 2 CPUs with 100 threads and 200 connections:

| Requests | Without | `maxRunning(threads: 2)` |
|----------|---------|-----------------|
| Only compute | 27,400 req/s, p99 74 ms | 36,000 to 39,000 req/s, p99 17 ms |
| Fast ones beside 50 that sleep | 27,200 req/s, p99 36 ms | 31,400 req/s, p99 10 ms |
| Wait 2 ms and compute 2.5 ms | 740 req/s | 760 to 780 req/s |
| Only wait (100 ms) | 976 req/s | 976 req/s |
| Wait 10 ms and compute 0.5 ms | 2,740 req/s | 2,280 to 2,360 req/s |

The last row is why it is off unless you set it: where every request
waits a while and computes little, each request then begins on a thread
that has to be woken, and at full load that costs more than the turns it
saves. It has no effect in fiber mode, and none in
[classic mode](classic.md), where PHP's own waits hold their thread.

Uploads are parsed by Go into temporary files that are removed after the
request, within the limits of `php.ini`
([Request bodies, forms and uploads](http-server.md#request-bodies-forms-and-uploads)).
`move_uploaded_file()` and `is_uploaded_file()` accept them in both
modes, during the request that uploaded them; in fiber mode use `$req->form()` and `$req->file('photo')`, which gives a
`Cairo\Http\UploadedFile` with `name`, `type`, `size`, `path`, `contents()` and
`moveTo()`.

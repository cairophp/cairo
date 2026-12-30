# Pitfalls: symptom, cause, fix

| Symptom | Cause | Fix |
|---|---|---|
| A user sees another user's data, randomly, under load | Request state in a static, global or singleton in fiber mode | Locals, `Request`, `Context::set()`; `RequestLocal::register()`; `cairo run --race` and `detectLeaks()` to find it; or isolated mode |
| `$_GET`/`$_POST`/`$_SERVER` empty, `filter_input()` null | Before {{version}} fiber mode filled no superglobals; since then: a task that outlived its request | Upgrade; `$req->query()`, `form()`, `json()`, `header()` work everywhere |
| `session_start()` throws `Error` | Before {{version}}: one PHP session per thread in fiber mode. From {{version}}: called outside an HTTP request (a gRPC method, a task after its request) | Update; start the session in the request's handler |
| `session_start()` throws `RuntimeException` ("Another task of this request…") | Two tasks of one request use its session at once | Read the session before `go()`, write it after `wait()` |
| Every GET path returns the home page | `GET /` is a catch-all in Go's patterns | Declare the root as `/{$}` |
| `echo` output never reaches the client | The handler also returned an answer, or a task echoed (before {{version}}: any `echo` in fiber mode) | Return `Response::text()`/`json()`, or echo and return nothing |
| All requests on a thread stall together | One long call of a C function (an image, a big `json_decode()`) or an unhooked blocking call in a fiber; PHP code that computes with time slices off (`--time-slice 0`, isolated mode) | `detectBlocking()`, `heavyRoutes()`; `offload()` for CPU; `nonBlocking([...])` for the extension |
| A counter or a cache in a static loses updates, or two requests both do the "first time" work, with time slices on (the default) | A time slice ended between the read and the write: another request of the thread ran in the middle | `Cairo\keepTurn()` before the read; better, no state shared by requests; `cairo run --race` names the lines |
| 50 waiting requests take 50 s on one thread | Isolated/classic mode, `Hook::NONE`, or a `new Fiber` of your own | Fiber mode with hooks; use `async()` instead of raw fibers |
| `socket is already in use by another fiber` / `persistent stream is in use by another fiber` | One connection shared by concurrent fibers | `Cairo\Pool` or a connection per request; persistent connections only in isolated/classic |
| Queries of two requests interleave / wrong results on a shared client | A static DB/Redis client shared across requests | A pool; one connection per fiber; multi-step sequences on their own connection |
| A connection fails right after a timeout | A wait ended by the deadline closes its connection on purpose | Reconnect (pools do it); catch, `discard()`, retry |
| Writes answered 200 but never committed (other servers) | Transaction left open on a reused connection | Cairo rolls back at request end for `beginTransaction()`; never `exec('BEGIN')` |
| Cleanup in `finally` fails after a timeout | Every wait under an ended context throws | `$ctx->withoutCancel(2)->run(fn () => ...)` |
| Cleanup in `finally` never runs for a request that timed out | A request stopped at its deadline is unwound past `catch` and `finally` | `Cairo\defer($fn)`, or an object whose destructor cleans up |
| `catch (\Throwable)` swallows the deadline, request still killed | 50 ms later the request is unwound like `exit()` | Let `ContextException` propagate; rethrow it in broad catches |
| `ini_set()`/time zone/locale "leaks" between requests | Thread-wide PHP state | Set once in `server.php`; isolated: undo in `resetAfterRequest()` |
| `set_time_limit()` does nothing | PHP's timer is per thread | `Middleware::timeout()` |
| Settings in `server.php` missing in WordPress scripts | Scripts-only classic apps don't run `server.php` per request (scripts in fiber mode do start from it) | `php.ini` or `auto_prepend_file` |
| Controller keeps data from a previous request | `[Ctrl::class, 'm']` is built once per thread | No properties holding request data; pass via arguments |
| Changes in `src/` not visible | Threads keep loaded code | `--watch` in dev; `SIGUSR1`, `cairo:reload`, `octane:reload` in prod |
| `SIGUSR1` reload refused (a file that returns an `App`) | The declaration changed (routes/servers) | Restart the process |
| `Cannot redeclare function` after a few requests (Laravel worlds) | A `require` guarded by a static flag runs again in a new world | `require_once`, `function_exists()`; or put the path in `warm` |
| `Cannot redeclare function Native\...` | Native stubs were `require`d | Only point tools at stubs, never include them; same for `cairophp/stubs` |
| `offload()` fails with a closure | Jobs are serialized to another thread | `OffloadTask` object, function name or `[Class::class, 'static']`, loaded by `server.php` |
| Streams/WebSockets cut after N seconds | `Middleware::timeout()` applies | `->noTimeout()` on the route |
| One request gets 500, log says `Allowed memory size of ... exhausted` | It passed `memory_limit`, which each request has for itself in fiber mode; its `catch` and `finally` did not run, destructors did | Use less (stream, chunk, generators), or `ini_set('memory_limit', ...)` in that handler |
| Thread dies, in-flight requests get 500 | A fatal error ends the thread: a function declared twice, one allocation past the hard limit (twice `memory_limit`); in isolated and classic mode also `memory_limit` | Fix the code; read a large file in pieces |
| `requests wait for memory` in the log | The PHP threads have `max_total_memory` (default 3/4 of the container's memory) | More memory, fewer threads, or requests that hold less |
| `two servers listen on :8080` at start | `new Http\Server(':8080')` twice | One object per address, kept in a variable |
| Published port answers nothing in Docker | Listening on `127.0.0.1` | `new Http\Server(':8080')` |
| Extension missing (`redis`, `imagick`) in the image | Static binary cannot load extensions | Compile it in (`cairo-build --extensions`), or the native image `-trixie` or glibc binary |
| Rust function call refuses `null` | Non-`Option` fields reject null | `Option<T>` or `#[serde(default)]` |
| `reentrant` error calling PHP from Go/Rust | No free place: `QuickFunc`, isolated/classic, or `maxInFlight()` | Call from `OnStart`/a goroutine, or with the `Func`'s own `ctx` in fiber mode without `maxInFlight()` |
| Too many DB connections | threads × pool max (× in-flight in framework runtimes) | Size `max`, `in_flight`, `--concurrency` against the DB limit |
| A relative path (`fopen('data/x.json')`, `require 'config.php'`) finds no file, or a file is written somewhere else | The working directory is the one the server was started in, on every thread; a script of classic mode works in its own folder | `__DIR__ . '/data/x.json'` or the framework's base path; never rely on where the server is started |
| `PHP_SAPI` checks misbehave | It is `cli` in a program's own code (`cairo run file.php`), `cairo` in its handlers, in a folder's scripts and under an `App` | Test for `cli` only where a terminal is meant |
| `Request` has no host | No host accessor up to 0.19; `header('Host')` is null | Isolated/classic: `$_SERVER['HTTP_HOST']`; framework request; or a known config value |
| A handler of a `cairo run` program changes a variable and the program (or the next request) does not see it | Each PHP thread has its own copy of what the handlers use | `Atomic::named()`, `Map::named()`, `Channel::named()`: [programs.md](programs.md) |
| `cairo run` stops at `serve()` with "cannot be copied" | A handler uses a thing of the program's thread: a PDO, an open file, `use (&$x)`, an unnamed channel | The error names it and the way out: `Cairo\Pool`, a task that owns it, a named one |
| amphp/Revolt script hangs or exits 255 under `cairo run` or `cairo php` | Its own event loop expects to resume fibers | `CAIRO_SCHEDULER=off cairo run worker.php` |
| Uploads > 2 MB fail | PHP defaults `upload_max_filesize=2M`, `post_max_size=8M` | A `php.ini` via `--php-ini` |
| The server exits with a segfault once Datadog's `ddtrace` traces, or every span is a trace of its own | Cairo ≤ 0.16.0 left PHP no reserved pointer; before {{version}} nothing opened a root span per request in fiber/isolated mode | Upgrade Cairo: from {{version}} each HTTP request has its trace with nothing to write (deploy.md, Observability) |
| A wait throws `Context\Deadlock`, or a request is a 500 with "deadlock: all tasks of ... are asleep" in the log | Every task of the request waits for another one: an `add()` with no `done()`, a channel that nobody sends on, receives from or closes, two locks in opposite orders | The log line names each place; give every wait its counterpart, `close()` a channel when its senders are done, take locks in one order |
| A wait throws `Context\TaskFailed`, or a request is a 500 with "a task of go() failed" in the log | An exception left a task of `go()` or of a `WaitGroup`, which ends the request | Catch the errors you expect inside the task and send them on the channel; use `Sync\Group` where the caller handles the failure; `getPrevious()` is the task's exception |
| Two requests both pass a `Cairo\Sync\Mutex` at once | They ran on two PHP threads: a `Mutex`, `Semaphore` or `Once` made with `new` is one thread's | `Mutex::named('name')` (also `Semaphore::named()`, `Once::named()`): one for the whole server. Across several servers, lock in the database |
| `LogicException` "this thread has not locked the shared mutex" | A named lock is released on the PHP thread that took it, and this `unlock()` ran on another (an `offload()` job, another request) | Lock and unlock in the same request: `$lock->with($fn)` |
| `TypeError` "an Atomic that holds an int was given float", or `LogicException` "the shared Atomic '…' holds …" | An `Atomic` holds the type it was first asked for with | Ask for it with the same kind of value everywhere: `Atomic::named('total', 0.0)` |
| A counter or a cache kept in a static property differs from request to request | Each PHP thread has its own memory, and requests land on different threads | `Cairo\Sync\Atomic::named()` for a number, `Cairo\Sync\Map::named()` for values: one for the whole server |
| `OverflowException` "the server's shared values are at their limit", or "as many shared names of this kind as it may" | A `Sync\Map` only grows until keys are deleted; or names are made from request data (`Atomic::named("user:$id")`) | `delete()` old keys, one `Map` with the id as the key, or raise `Config::sharedLimits()` / `shared:` in cairo.yml |
| A value sent on a `Channel` never arrives in another request | `new Channel()` is one PHP thread's, and the other request ran on another thread (or the channel was made anew) | `Channel::named('name', $capacity)`: one for the whole server |
| `LogicException` "the shared channel '…' has a capacity of N, and was asked for with M" | Two places ask for one name with different capacities; the first decided | One constant for the capacity |
| The log says "a task ended with a Cairo\Sync\Mutex locked, which was unlocked for it" | Code took `lock()` and left without `unlock()` (an exception, a deadline, an early return) | `$lock->with($fn)`, which unlocks on every way out |
| `async()` tasks sharing one `Redis` (phpredis) object get each other's values | Cairo ≤ 0.16.0 did not gate phpredis | Upgrade (gated by default) |
| Load test shows a p99 of many seconds with a fine median | Newest-first under overload: the requests that lost their place wait for the oldest's turns, every fourth | `maxQueueWait(1..3)`: they get a 503 in time; do not set `newestFirstAfter(0)` |
| Under overload every request times out, CPU at 100% | Requests served in arrival order are all as old as the client's timeout | Keep `newestFirstAfter()` on (default); cap fiber mode with `maxInFlight()`; shed with `maxQueueWait()` |
| `503` with `Retry-After` under upload load | `maxBodies()` budget (256 MiB) used up | Raise `maxBodies()` to what memory allows |
| Laravel served via `$http->fallback($kernel)` leaks state | Nothing resets the app between requests | `cairophp/laravel` or the Octane driver |

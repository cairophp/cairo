---
name: cairo-laravel
description: Serve and write Laravel apps on Cairo, through the runtime cairophp/laravel (cairo:serve, config/cairo.php, a world per request, connection pools) or the Octane driver cairophp/laravel-octane. Use for any Laravel work in an app that Cairo serves or will serve.
---

# Laravel on Cairo

Read the `cairo` skill first: it has Cairo itself (modes, deadlines,
deployment). This one is what changes for a Laravel app. `cairo skills publish --laravel` of
Cairo v{{version}} wrote it (run that again after the app moves to
another Cairo); the two packages have versions of their own, so
check the installed ones (`composer show cairophp/laravel
cairophp/laravel-octane`) and their README in `vendor/` when a flag or key
here is not there.

The `cairo` skill has the full docs of the release beside it: the guide
[A Laravel app on Cairo, through Octane](../cairo/docs/laravel.md) builds such an app step by step, and
[Frameworks](../cairo/docs/frameworks.md) is the reference.

## Pick the package

| The app | Package | How it runs |
|---|---|---|
| Uses no API of Laravel Octane | `cairophp/laravel` (the runtime) | fiber mode: a thread boots **one** app and runs each request in a **new world** on it |
| Uses `Octane::concurrently()`, `Octane::tick()`, Octane's tables or cache, or is run with `octane:*` commands | `cairophp/laravel-octane` (the driver) | isolated by default (Octane's model); `--mode=fibers` is served by the runtime |

Both need PHP 8.2+ and Laravel 11, 12 or 13, and the `cairo` binary on
`PATH`, in the app's root, or named with `--binary`. Never serve Laravel
with `$http->fallback($app->make(Kernel::class))` in a `server.php` of your
own: nothing would keep the requests apart.

## The runtime (cairophp/laravel)

```sh
composer require cairophp/laravel
cairo run artisan cairo:install     # server.php in the root + config/cairo.php (--force overwrites)
cairo run artisan cairo:serve       # foreground; --watch reloads on change; -v reports what is shared
```

`php artisan` works as well as `cairo run artisan` where a PHP CLI is
installed. With the cairo CLI (Cairo 0.18), `cairo init --laravel` runs the
two commands above and writes `cairo.yml` and a production `php.ini`
(`--octane` adds Laravel Octane and its Cairo driver); `cairo serve` serves
the app.

| Command | What it does |
|---|---|
| `cairo:serve` | Runs `cairo serve server.php` in the foreground |
| `cairo:reload` | New threads boot the app again and take over, in-flight requests end on the old ones. New code after a deploy; a new address or thread count needs a restart |
| `cairo:stop` | Stops once the requests it holds have ended |
| `cairo:status` | Exit code 0 when running, 1 when not |

A server started with `cairo serve server.php` directly (a container, a
systemd unit) takes `SIGUSR1` to reload and `SIGTERM` to stop.

`server.php` is the app's own file: Laravel answers from its fallback
route, so routes of Cairo's (a WebSocket, a health check) go on `$http`
next to it, and other servers (gRPC) on `$app`.

With a `cairo.yml` in the app's root (cairophp/laravel 0.5, Cairo 0.18;
`cairo init --laravel` of the cairo CLI writes one), Laravel answers on the
HTTP server the file declares: `server.php` takes it with
`$http = $runtime->http($app)` (not `$app->http($runtime->address())`,
which the runtime then refuses), and the file's `listen` is the address.
What the file sets (`threads`, `limits.max_in_flight`, `limits.max_requests`,
`limits.max_queue_wait`, `app.mode`, `public_dir`) wins over
`config/cairo.php` and the options; keep `in_flight` equal to
`limits.max_in_flight`, because it still sizes the pools. Octane's
`octane:cairo` reads the file the same way.

`config/cairo.php` (an option of `cairo:serve` wins, also over a cached
config):

| Key | Option | Default | Meaning |
|---|---|---|---|
| `host`, `port` | `--host`, `--port` | 127.0.0.1, 8000 | listen address |
| `threads` | `--threads` | `auto` | PHP threads, one booted app each (`auto`: one per CPU the process may use; a container's CPU limit counts, from Cairo 0.16.1) |
| `in_flight` | `--in-flight` | 8 | requests a thread runs at once, each in its own world |
| `max_requests` | `--max-requests` | 500 | requests for each in-flight place before the thread is replaced; 0 never |
| `timeout` | `--timeout` | 30 | seconds a request may take |
| `stop_when_client_leaves` | `--stop-when-client-leaves` | off | end a request at its next wait once its client is gone (runtime 0.3+) |
| `max_queue_wait` | `--max-queue-wait` | 0 | seconds a request may wait for a place before it gets a 503; 0 no limit (runtime 0.3+, Cairo 0.16+). Set 1 to 3 in production: without it the requests that lose their place under overload wait as long as the overload lasts |
| `pool` | `--pool` | `request` | database and Redis connections from the thread's pools: `request`, `statement` or `off` |
| `pool_max` | `--pool-max` | `in_flight` | connections a thread opens to one server |
| `warm_framework` | `--warm-framework=off` | on | each thread requests a page the app does not have (`GET /__cairo/warm`, answered 404 by the app's own handler) once before it serves (runtime 0.4+) |
| `warm` | `--warm` | none | paths each thread requests once before it serves; from runtime 0.4 also `CAIRO_WARM=/,/login` in `.env` |
| `leaks` | `--leaks` | off | log what requests still share (for test runs) |

### A new world for each request

Each request starts with the app exactly as boot left it, its own values
for every property of the app's objects and every static property, and
what it changes is gone when it ends. Nothing has to be reset, there are
no Octane listeners to register, and a package needs no Octane support.

Before the first request each thread does what Laravel does at first use
(the common services, the Eloquent models of `app/Models`, the default
database connection's object), so no request pays for it. From runtime
0.4 each thread also requests `GET /__cairo/warm` once through the HTTP
kernel: it passes the global middleware and is answered 404 by the app's
exception handler, so what Laravel builds for every request is built (3 to
10% less CPU for a request). An app with a fallback or catch-all route
gets none, and `'warm_framework' => false` turns it off, for an app whose
404 does something a booting thread should not do. `warm` adds paths that
each thread requests the same way: name pages any visitor gets (`/`,
`/login`), never a page that depends on a user, since what a warm request
leaves in a static or a booted service is where every request starts. A
warm path that fails is logged and skipped. A warm request has the header
`X-Cairo-Warm: 1`: a global middleware that counts or logs requests leaves
it out by that header, and never lets it open anything, because a client
can send it too.

### What stays shared (and how to write for it)

A world does not cover:

- function `static` variables and global variables;
- what PHP has once per thread: `date_default_timezone_set()`, `ini_set()`,
  `error_reporting()`, `setlocale()`;
- the contents of PHP collections built at boot (`ArrayObject`, `WeakMap`,
  `SplObjectStorage`) and dynamic properties (`-v` lists them);
- an object that boot made and nothing reachable from the container or a
  static holds;
- what a C extension keeps (a connection an extension opened at boot).

So: set thread-wide PHP state in a service provider's `boot()` or
`config/app.php`, never per request (use Carbon or `App::setLocale()`
instead of `setlocale()`; pass time zones to Carbon). Run the test suite
against `cairo:serve --leaks` before going live.

**The redeclare trap.** Code that does something to the thread and
remembers it in a static runs again in the next request, which starts with
the static as boot left it:

```php
if (!self::$loaded) {                 // the request's own
    self::$loaded = true;
    require __DIR__ . '/helpers.php'; // the thread's: "Cannot redeclare function" next time
}
```

Ask PHP instead (`require_once`, `function_exists()`, `defined()`), or name
a path that runs it in `warm`. The same in boot is fine: boot runs once.

**Output.** `echo`, `print_r()` and `dump()` write to the server's output,
not the client: return a response (`response()->json()`, a view). `dd()`
shows its page in the browser from Cairo {{version}} on; before, it ended
the PHP thread.

### Connection pools

A thread has a pool for each database and Redis server; a request takes a
connection at its first statement. `DB::connection()` and
`Redis::connection()` are still Laravel's objects; nothing in the app
changes.

| `pool` | A request's database connection |
|---|---|
| `request` (default) | kept from the first statement to the end of the request: `SET`, temporary tables, `GET_LOCK()` work |
| `statement` | taken per statement (a transaction or cursor keeps it until it ends): far fewer connections, but session state between statements is lost |

Per connection in `config/database.php`:

```php
'mysql' => [
    'driver' => 'mysql',
    // ...
    'pool' => [
        'max' => 16,          // connections a thread opens
        'wait' => 2.0,        // seconds to wait for a free one (none: until the deadline)
        'lifetime' => 1800,   // retire after (0: never)
        'idle_time' => 300,   // retire when unused this long (0: never)
        'hold' => 'request',  // or 'statement'; databases only
    ],
],
'sqlite' => ['driver' => 'sqlite', /* ... */ 'pool' => false],   // keep Laravel's own
```

Pooled: `mysql`, `mariadb`, `pgsql`, `sqlsrv`, and Redis through Predis.
Not pooled: SQLite, a connection given a PDO by hand, phpredis, Redis
clusters. Size the database for `threads × pool max` connections. A
transaction a request left open is rolled back when its connection goes
back; a Redis client between `MULTI` and `EXEC` at the end of a request is
closed.

**phpredis** (`REDIS_CLIENT=phpredis`) is one connection for each
request's app, so only the tasks of one request share it
(`Concurrency::run()`, `Cairo\async()`). From Cairo 0.16.1 their
commands take turns on it with nothing to set. On 0.16.0 and older they
read each other's replies: add
`$app->nonBlocking(['redis'], perConnection: true)` to the app's
`server.php`, or use Predis. A `MULTI`/`EXEC`, a pipeline or a
subscription that tasks share is wrong on any client: give each task its
own connection.

**The runtime does not boot on Laravel 11 or 12** up to 0.3.0 with the
pools on (`Cannot bind an instance to a static closure`, from
`RedisManager`): upgrade the runtime to 0.3.1. `pool` set to `off` boots meanwhile.

### Datadog and other tracers

Datadog's tracer (`ddtrace`) with its Laravel integration works on the
runtime and the driver from Cairo {{version}} on with nothing to write:
Cairo opens a root span for each request, the integration names it by the
route (`Closure lab/home`, `App\Http\Controllers\...@show`), and the spans
of tasks started with `Cairo\async()` are in the request's trace. Checked:
6 requests at once arrived as 6 traces with their Redis and event spans.
Do not open a span per request in a middleware or an Octane listener: an
older Cairo needed it, and Datadog's integration closes a span that a
listener opened. Put `datadog.trace.generate_root_span = 0` and
`datadog.trace.auto_flush_enabled = 1` in `php.ini` to be rid of one stray
trace per thread, and expect the app's boot to arrive as small traces once
per thread.

One limit is the tracer's: a span of its integrations (a query, a Redis
command, `curl_exec`, the controller) is skipped while the same function
runs in another fiber of the thread, so under load some are missing. The
`cairo` skill's `references/deploy.md` has the table by mode. For a span
per request with no extension, `$app->tracing()` exports OTLP, which a
Datadog Agent takes.

### Concurrency inside a request

`Concurrency::run()` gets a `cairo` driver, the default wherever the config
names `process` or `fork`:

```php
[$users, $orders] = Concurrency::run([
    fn () => User::count(),
    fn () => Order::where('status', 'open')->count(),
]);
```

Each task is a fiber with its own world and its own pooled connection, so
the two queries really run at once; results are returned as they are (no
serialization); a task's exception reaches the caller once the others have
ended. A task has Laravel's `Context` of the request but not its user or
route: pass what it needs in. `Cairo\async()`/`await()` work too.

A task has its transactions to itself, as it has its connection: it is not
inside a transaction that the request has open, it cannot see what that one
has written so far, and its own `DB::transaction()` commits by itself. Up to
cairophp/laravel 0.5.1 the tasks of `Cairo\async()` and `Cairo\go()` shared
one count of open transactions, and rows written in several tasks at once
could be lost: there, use `Concurrency::run()` for tasks that write.

### Deadlines and clients that leave

Past `timeout` (counted from the request's head, so a slow upload and the
wait for a thread count): the client gets 504, the request's waits throw
`Cairo\Context\DeadlineExceeded` (Laravel reports it like any exception),
code that catches it and goes on is unwound 50 ms later like `exit()`
(destructors run, `finally` does not), its transaction is rolled back and
its world dropped. Neighbours on the thread are untouched.

A client that leaves does **not** stop the request (as under PHP-FPM), so a
request that writes in several steps finishes; streamed responses
(`response()->stream()`, `eventStream()`, downloads) are the exception and
stop at their next wait.
`stop_when_client_leaves` (off by default) ends every request at its next
wait once its client is gone, with `Cairo\Context\Canceled`: its
transaction is rolled back and nothing is logged. Turn it on for an app
whose requests wait on slow dependencies while clients give up; leave it
off when a request writes in steps that are not one transaction.

### Routes beside Laravel's (routes/cairo.php)

`routes/cairo.php` (runtime 0.5+, and both modes of the Octane driver) runs
on each thread with Cairo's server as `$http`; its routes are answered
before Laravel's fallback. Put a hot route that needs nothing of Laravel
there, answered in Go or Rust with no PHP:
`$http->get('/api/v1/chirps', new Cairo\Http\GoRoute('chirps.feed'));`
(`RustRoute` for Rust). No Laravel middleware, session or auth runs for it,
and a Laravel route with the same method and path is never reached (logged).
A route that needs Laravel stays in Laravel and calls a native function.

### Packages that follow Octane

The runtime sets `$_SERVER['LARAVEL_OCTANE']` and fires
`Laravel\Octane\Events\RequestReceived`, `RequestHandled` and
`RequestTerminated`, also without `laravel/octane` installed. Telescope and
other Octane-aware packages work. Octane's own reset listeners are not
registered (a new world already did their work); listeners the app added
to `octane.listeners` are.

## The Octane driver (cairophp/laravel-octane)

```sh
composer require laravel/octane cairophp/laravel-octane
cairo run artisan octane:start --server=cairo            # or OCTANE_SERVER=cairo in .env
cairo run artisan octane:cairo --mode=fibers --workers=4 --concurrency=16
cairo run artisan octane:start --server=cairo --watch    # development
cairo run artisan octane:reload --server=cairo           # after a deploy
```

| Option | Default | Meaning |
|---|---|---|
| `--mode` | `isolated` | or `fibers` (also `octane.cairo.mode`) |
| `--workers` | CPUs | PHP threads |
| `--concurrency` | 8 | fiber mode: requests per thread at once |
| `--max-requests` | 500 | per booted app (fiber mode: times `--concurrency`) before the thread is replaced |
| `--max-queue-wait` | none | seconds a request may wait for its turn before it gets a 503 (Cairo 0.16+) |
| `--stop-when-client-leaves` | off | fiber mode: end a request at its next wait once its client is gone (isolated mode always does) |
| `--detect-leaks` | off | log what a request leaves behind (development) |
| `--binary` | `cairo` on `PATH` | the binary |

- **Isolated** (default): each thread boots the app and runs one request at
  a time; Octane's listeners flush state between requests, as on its
  other servers. Everything Octane documents about state
  (singletons holding the request, static caches) applies.
- **Fibers**: served by the runtime above (installed with the driver), so
  its world model, pools, `warm` (from `config/cairo.php` if present) and
  shared-state rules apply.
- `Octane::concurrently()` runs its tasks as fibers of the request, really
  at once, with the request's app.
- `max_execution_time` of `config/octane.php` (30) is the request timeout.
- Octane's commands need `pcntl`; the Cairo binary has it.
- HTTPS is not in the driver: end TLS in a proxy, or use the runtime with
  Cairo's own TLS in `server.php`.

**Choosing `--concurrency`**: keep 8 for pages that compute; raise it
(16 to 64) when requests mostly wait on queries and HTTP calls, where it
scales nearly linearly. Measured (2 CPUs, two queries and two calls of
200 ms): isolated 40 workers 95 req/s at 267 MB, fibers 4 × 64 534 req/s at
233 MB. Connections: `--workers × --concurrency` at most.

**Database transactions** a request left open are rolled back at its end
in both modes.

## Deploying

Runtime, in a container (no artisan process; signals reach Cairo):

```dockerfile
FROM ghcr.io/cairophp/cairo:{{minor}}
COPY --chown=cairo:cairo . /app
ENV CAIRO_HOST=0.0.0.0 CAIRO_PORT=8080
CMD ["serve", "server.php"]
```

`config/cairo.php` reads its keys from the environment (`CAIRO_HOST`,
`CAIRO_PORT`, `CAIRO_THREADS`, `CAIRO_IN_FLIGHT`, `CAIRO_POOL`, ...: the
file names each), so a container sets them without editing it. The default
host is 127.0.0.1, which a container must change. A cached config
(`config:cache`) holds the values of the moment it was cached: cache it
where those variables are already set, or set the keys in the file.

Octane driver, in a container:

```dockerfile
FROM ghcr.io/cairophp/cairo:{{minor}}
COPY --chown=cairo:cairo . /app
ENV LARAVEL_OCTANE=1 \
    APP_BASE_PATH=/app \
    CAIRO_OCTANE_HOST=0.0.0.0 \
    CAIRO_OCTANE_PORT=8080 \
    CAIRO_OCTANE_PUBLIC_PATH=/app/public
CMD ["serve", "vendor/cairophp/laravel-octane/bin/cairo-worker.php"]
```

`CAIRO_OCTANE_MODE=fibers`, `CAIRO_OCTANE_CONCURRENCY`,
`CAIRO_OCTANE_WORKERS` and `CAIRO_OCTANE_MAX_REQUESTS` match the flags.

Either way:

- Run `composer install --no-dev --optimize-autoloader`,
  `php artisan config:cache`, `route:cache`, `view:cache` and
  `event:cache` in the build, not at start.
- Migrations, queues and the scheduler are commands: `cairo run artisan
  migrate --force`, `cairo run artisan queue:work`, `cairo run artisan
  schedule:work` (separate processes or containers).
- After a deploy: `cairo:reload` / `octane:reload` (or `SIGUSR1`). A changed
  `.env` needs a restart, not a reload.
- Files under `public/` are served by Go; PHP and hidden files never are.

## Checklist for a Laravel change on Cairo

1. Which package serves the app (`composer.json`) and which mode?
2. Nothing per request into a function `static`, a global, `ini_set()`,
   `setlocale()` or the time zone.
3. No `echo`/`dump()` as the answer; return a response.
4. Code that `require`s or declares in a request uses `require_once` /
   `function_exists()`.
5. Long CPU work goes to a queue or `Cairo\offload()`; waits are fine.
6. New database connections have a sensible `pool` entry, and the database
   allows `threads × pool max`.
7. Run the tests, then the app under `cairo:serve --leaks` (or
   `--detect-leaks`) with real traffic, and read the log.

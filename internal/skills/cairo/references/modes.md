# Modes: how requests share a PHP thread

Cairo runs PHP in one of these ways. In all of them a hooked wait suspends only the
fiber that waits, and `Cairo\go()`, `async()`, `await()`, channels,
`select()`, contexts and `offload()` work. What changes is whether other
**requests** run on the thread meanwhile.

| | Fibers (default) | Isolated | Classic | A folder | A script |
|---|---|---|---|---|---|
| Start | `cairo run server.php` | `cairo run --mode isolated server.php`, or `Config::concurrency('isolated')` | `cairo run --mode classic server.php`, or `Config::concurrency('classic')`; `$http->scripts($dir)` for scripts | `cairo run public/` | `cairo run file.php` |
| Requests on a thread at once | many, a fiber each | one | one, in a new PHP request | one, PHP's own SAPI request | the script |
| App boots | once, handlers copied to each thread | once, handlers copied to each thread | every request | every request | once |
| Globals and statics | shared by the thread's requests | kept between requests (you reset) | fresh per request | fresh per request | the script's |
| `$_GET`, `$_POST`, `$_SERVER`, `echo`, `header()`, `exit()` | yes, each request its own (from {{version}}) | yes | yes | yes | CLI's |
| `session_start()` | yes, each request its own (from {{version}}) | yes, closed after each request | yes | yes | yes |
| Fit for | APIs, gRPC, streams, many waits | frameworks, legacy with globals | WordPress, script apps | a folder as under PHP-FPM | commands, workers |

## Fiber mode

Each request starts in a fiber; a wait suspends it and the thread runs the
next one. What PHP keeps once per thread follows from that:

- `session_start()` and `$_SESSION` are each request's own (from
  {{version}}; before, `session_start()` threw). Two requests of one visitor
  run one after the other, as under PHP-FPM: the second waits in
  `session_start()` and holds no thread. `session_write_close()` early lets
  it go on. Set a save handler and session settings before `serve()`: what a
  handler sets is for its own request only. Only one task of a request may
  use the session at a time.
- `set_time_limit()` returns false and changes nothing. Deadlines come from
  `Middleware::timeout()`.
- `ini_set()`, `date_default_timezone_set()`, `setlocale()` change the
  thread for every request: set them in `server.php`.
- PHP's own way to read a request and to answer it works, each request with
  its own, also after a wait (from {{version}}): the superglobals,
  `php://input`, `filter_input()`, `echo`, `header()`, `setcookie()`,
  `http_response_code()`, `flush()`, `exit()`. A handler that returns
  nothing answers with what it echoed; one that returns an answer sends
  that, with the headers it set beside it, and its `echo` goes to the
  server's output. An answer of 1 MiB or more, or one that was flushed, is
  streamed.
- A task (`go()`, `async()`) reads its request's superglobals while the
  request runs; its `echo` goes to the server's output, and `exit()` ends
  the task alone.
- An output buffer belongs to the request (or `async()` task) that opened
  it; one that a handler leaves open is part of its answer when it returns
  nothing.
- `putenv()` and PHP's default locale (`Locale::setDefault()`, from 0.13.2)
  are each request's own.
- A plain static or global is one value for all requests of the thread.

### Is the code fiber-safe?

Not safe:

```php
final class Auth { public static ?User $current = null; }   // request B overwrites A
$GLOBALS['tenant'] = $tenant;                                 // same problem
```

Safe:

```php
function show(Request $req, Context $ctx): Response
{
    $user = userOf($req);          // a local
    Context::set('user', $user);   // this request and its async() tasks
    return Response::json(['id' => $user->id]);
}
```

Tools for code you cannot change:

- `Cairo\RequestLocal::register(Auth::class, 'current')` in `server.php`
  (before the server starts): each request gets its own value of that
  static. See [concurrency.md](concurrency.md#request-state).
- `Config::detectLeaks()` logs statics that a request changed (development
  only, it reads every static after each request).
- `cairo run --race` logs statics, and properties of shared services, that
  two tasks race for, with the lines that read, changed and wrote each
  (development and CI; the server exits with status 66 when it found one).
  See [concurrency.md](concurrency.md#finding-races).
- `Cairo\World` gives each booted app its own statics (framework runtimes).
- Or run the app in isolated mode.

A static that holds what every request shares (config, a compiled route
table, a template cache) is fine.

### Whole scripts in fiber mode

From {{version}} `$http->scripts($dir)` needs no mode: in fiber mode many
scripts run at once on a thread, and a script that waits lets the others run.
WordPress, Laravel and Symfony run from their own `index.php`, unchanged.

```php
<?php // server.php
use Cairo\Http\Server;
use Cairo\Middleware;

$http = new Server(':8080');
$http->use(Middleware::timeout(30));
$http->scripts(__DIR__ . '/wordpress');
$http->serve();
```

- Each script has its own globals, functions, classes, statics, constants,
  included files, class loaders, error handlers, shutdown functions,
  `ini_set()`, time zone, session and working directory.
- It starts from what `server.php` set up (its functions, classes, constants,
  loaders, `ini_set()`), not its variables. Declaring the same function in both
  is `Cannot redeclare`: keep `server.php` small.
- Also its own: `mb_*` encodings, `bcscale()`, libxml's switches.
- Still shared by the process or the thread: `setlocale()`, `umask()`, what
  another C extension keeps.
- A fatal error ends that script only (500).
- `threads()` is about the number of CPUs here, not of requests that wait;
  bound database connections with `maxInFlight()`.
- Choose classic mode for an app whose extensions block (`detectBlocking()`
  finds them), or that needs one of the shared things.

## Isolated mode

```php
Config::concurrency('isolated');
Config::threads(16);                                         // = requests at once
Config::resetAfterRequest($currentUser, fn () => Cache::flushLocal());

$http->get('/legacy', function (): void {
    header('Content-Type: application/json');
    echo json_encode(['id' => $_GET['id'] ?? null, 'ip' => $_SERVER['REMOTE_ADDR']]);
});
```

- Filled per request: `$_GET`, `$_POST`, `$_FILES`, `$_COOKIE`, `$_SERVER`,
  `$_REQUEST`, `filter_input()`. A handler that returns nothing answers with
  what it echoed, its `header()` calls and `http_response_code()`.
  `flush()`, `headers_send(103)`, `fastcgi_finish_request()` work, and
  `exit()` ends the request alone (from {{version}}).
- After each request: superglobals cleared, the session written and closed,
  `mt_srand()` seed forgotten, `putenv()` undone, an open output buffer
  flushed into the answer, and `reset()` called on everything given to
  `resetAfterRequest()` (objects with `reset()`, `Cairo\Resettable`,
  Symfony's `ResetInterface`, or callables).
- **Not** reset: `ini_set()`, time zone, `setlocale()`,
  `mb_internal_encoding()`, cwd, error handlers, stream wrappers,
  statics, shutdown functions (they run when the thread ends). Undo a
  per-request change in a `resetAfterRequest()` callable.
- Requests that find all threads busy wait in Go in one FIFO queue.
- The thread takes its next request only after `Context::defer()` work is
  done.
- **Threads = concurrency.** Start at about 4 threads per CPU for apps that
  mostly wait; raise while watching p99. Too many threads for CPU-bound work
  raises p99 without raising throughput.
- `async()` tasks inside a request still overlap their waits.

## Classic mode

Every request is a new PHP request, as under PHP-FPM: the app's files load
again, and its functions, constants and globals are its own.

```php
<?php // server.php
use Cairo\Config;
use Cairo\Http\Server;

Config::concurrency('classic');
Config::threads(8);

$http = new Server(':8080');
$http->scripts(__DIR__ . '/wordpress');
$http->serve();
```

`scripts($dir, $front = 'index.php')` routes like nginx `try_files` +
`fastcgi_split_path_info`: `/a.php` runs it, `/x.php/more` sets `PATH_INFO`,
a directory runs its `index.php` (`/dir` redirects 301 to `/dir/`), other
files are served by Go, and any other path runs the front controller.
Hidden files and anything that holds PHP (`.php`, `.inc`, `.php.bak`) are
never sent as files.

- The script runs on the thread's own stack, not in a fiber: its waits hold
  the thread, as an FPM worker's would. `Middleware::timeout()` still stops
  it (a socket wait or `sleep()` throws `DeadlineExceeded`; a wait inside
  curl or PDO PostgreSQL is not cut short).
- `async()`/`await()` inside a script do overlap.
- When **every** route is `scripts()`, each request is PHP's own SAPI
  request with no Cairo PHP around it (as fast as nginx+FPM).
  `server.php` only sets the server up then: what it sets in PHP
  (`ini_set()`, constants, required files) does **not** reach scripts. Put
  such settings in `php.ini` or `auto_prepend_file`. Its Go-side settings
  (middleware, deadline, cache, sendfile) still apply.
- A fatal error ends that request only (500); the thread takes the next one.
- `putenv()` is the request's own; the process environment is read-only
  (C libraries such as libpq do not see a `putenv()`).
- Each request opens new DB connections unless you use persistent ones
  (`PDO::ATTR_PERSISTENT`), which stay with the thread.
- The deadline is `Middleware::timeout()` (or `--timeout` for a folder).
  Without either, a folder uses
  `max_execution_time` of `php.ini` as the deadline, in wall time, and
  `set_time_limit()` does not change it.

## A folder

```sh
cairo run wordpress/                               # a folder = document root
cairo run --listen :80 --threads 16 --timeout 30s --compress public/
```

Classic mode with no `server.php`. Settings come from
flags: `--listen` (`:8080`), `--threads` (size like `pm.max_children`),
`--timeout`, `--compress`, `--php-ini`, `--watch`. No other Go middleware.

## Scripts

`cairo run file.php` with a file that starts no server
([programs.md](programs.md#a-script)); `cairo php file.php` is the older
command for it. The binary is PHP's CLI: `PHP_SAPI` is `cli`, `$argv`, STDIN/STDOUT, exit
codes, `#!` line, no time limit. The script is the first fiber of a
scheduler:

- A script that starts no task pays nothing: waits block as under `php`.
- `async()` tasks overlap their waits; tasks not awaited are canceled when
  the script ends. `await()` what must finish.
- `offload()` runs the job in place (no offload pool in the CLI).
- A deadlock (every fiber waiting on something nothing can wake) ends the
  command with status 255 and a message, instead of hanging.
- Programs with their own fiber event loop (amphp v3/Revolt) must run with
  `CAIRO_SCHEDULER=off cairo run worker.php` (a script, not a server).
- Waits on standard input, a terminal, a pipe, a named pipe's other side and
  a child (`pcntl_waitpid()`) hold only their own task (from {{version}}).
- `pcntl` signals work (`pcntl_signal`, `pcntl_async_signals`,
  `pcntl_alarm`), not `pcntl_fork()`. A handler that waits needs the script
  to wait with its thread (one fiber).
- Name the binary `php` (`ln -s /usr/local/bin/cairo /usr/local/bin/php`;
  the image has it) for shebangs and Composer scripts. `PHP_BINARY` is the
  Cairo binary, so Laravel's scheduler, Symfony's `Process` and PHPUnit's
  process isolation (`PHP_BINARY` alone, the test on stdin) work.
- `CAIRO_PHP_CLI=/usr/bin/php` hands every `cairo php` command to another PHP.

## Choosing the mode at the command line

`cairo run --mode fiber|isolated|classic server.php` (from {{version}}) takes
the place of `app.mode` in `cairo.yml`. Code that calls
`Config::concurrency()` with another mode is refused at start, naming both
places: leave the call out of code whose mode the command should choose.

- `--mode classic index.php`, a file that makes no servers: each request runs
  it, as PHP-FPM would. Without the flag it runs once, as a script.
- A folder is always classic: `--mode isolated public/` is an error, because
  its scripts declare their functions again in every request.
- `PHP_SAPI` is `cairo` in every handler and served script, `cli` in the
  program's own code.

## Mixing modes

One mode per app. To run a legacy part isolated beside a fiber-mode API,
run two processes on two ports behind a proxy.

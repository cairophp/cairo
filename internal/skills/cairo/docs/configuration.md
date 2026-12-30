# cairo.yml: an app's settings in one file

New in 0.18. `cairo.yml`, in the app's root, holds everything about an app
that is not its code: the Cairo and PHP it runs on, the file it serves, its
php.ini and PHP settings, the PHP threads, the limits, the servers and the
detectors. `server.php` keeps what is code: the routes, the gRPC services,
the middleware and the handlers. A server of the file gives its settings to
the server that the code makes on the same address, and the code sets the
rest with [`Cairo\Config`](programs.md#settings). A file is optional: an app
without one is configured in code and with flags.

```yaml
cairo: "0.21"
php: "8.4"

app:
  entry: server.php

php_ini: php.ini
ini:
  date.timezone: Africa/Cairo

threads: ${CAIRO_THREADS:-auto}

limits:
  max_requests: 10000
  max_memory: 256M

http:
  - listen: ${CAIRO_LISTEN:-127.0.0.1:8000}
    public_dir: public
    compress: true
    health: true

diagnostics:
  slow_requests: 2s
```

```php
<?php // server.php

declare(strict_types=1);

use Cairo\Http\{Request, Response, Server};

$http = new Server();   // with no address: the file's first HTTP server
$http->get('/', fn (Request $req): Response => Response::text("hi\n"));

$http->serve();
```

`cairo init` of the [cairo CLI](cairo-cli.md) writes a `cairo.yml` and a
production `php.ini` for an app. `examples/config` in the Cairo repository is
a working app with one.

## Where it is read from

- `cairo run` reads `cairo.yml` in the current directory, or the file that
  `--config FILE` or `CAIRO_CONFIG` names. With no file argument it runs
  `app.entry`. The runtime does not look in the directories above; the
  [CLI](cairo-cli.md) does, and names the file it found.
- `cairo run FILE` reads the file of the current directory when it belongs to
  you, to root or to whoever owns `FILE`: they chose the code anyway. Another
  user's `cairo.yml` in a folder that others may write stops the command;
  `--config` or `CAIRO_CONFIG` names one to use it all the same.
- PHP's command line in that directory (`cairo run -r`, `cairo php`) starts
  with the file's php.ini and its `ini:` settings, before its own `-d`
  options, when the file belongs to you or to root, and is a file (not a FIFO
  or a device) reached through a link only that you or root made (name another
  user's with `CAIRO_CONFIG`). `cairo admin` takes the socket from the same
  file under the same rule. The PHP that the script starts (`PHP_BINARY`) goes
  by the same file, and reads it under the same rule again: a file that
  someone else put in its place meanwhile is refused there too. A file that
  the script names in `CAIRO_CONFIG` for it is read as any named file.
- The binary run as PHP itself (installed as `php`, as in the images, or
  started with PHP's own arguments) reads only the file that
  `CAIRO_CONFIG` names, never one in the directory it runs in: `php -l`
  or a tool in a checkout you do not trust does not take that checkout's
  settings, as PHP's own command line takes no php.ini from there.
- A flag comes first, then the environment (`CAIRO_THREADS`,
  `CAIRO_TIME_SLICE`), then the file, then Cairo's default.
  `cairo run --listen ADDR` is the address of the file's first HTTP server.
- A setting that the file and `server.php` both set stops the server, and
  the error names both places: set each thing in one place. Code that sets
  something only where the file does not asks `Config::configured('threads')`,
  or of a server `$http->configured('publicDir')`, and
  `Config::configured('http')` says that the file declares an HTTP server.
- `Config::mode()` tells the mode the program serves in (`fibers`,
  `isolated` or `classic`), whether the file or the code set it: a library
  that keeps something for each request asks this before it chooses how.

## php.ini

`php_ini` names the app's php.ini. Without it, PHP starts with Cairo's
defaults and nothing else: no php.ini that `$PHPRC` or PHP's own search
would find on the machine, so a server never depends on what a machine
happens to have. `ini:` sets single settings after the file's, which is the
place for what differs from one machine to the next:

```yaml
php_ini: php.ini
ini:
  memory_limit: ${PHP_MEMORY_LIMIT:-256M}
```

Each value is written as a quoted string, so it is one setting whatever
its characters: a `;`, a `"` or a `&` in a password is part of it. What
php.ini reads only bare stays bare: a number or a size (`256M`), a boolean
word (`On`), and an expression of the `E_` constants (`E_ALL &
~E_DEPRECATED`). A value that comes from the environment is always
quoted. An error about a value from the environment names its
`${NAME}`, never the value.

`--php-ini` or `CAIRO_PHP_INI` still name another file. `ini:` cannot set
`max_execution_time` or `max_input_time`: a request's deadline is
`Middleware::timeout()` ([Context and deadlines](context.md)). Nor can it,
or a php.ini or `-d`, turn on `opcache.huge_code_pages`: Cairo puts its own
code on huge pages (`--huge-pages`).

The php.ini that `cairo init` writes is for production: opcache on, with
`opcache.validate_timestamps = 0` (`--watch` and a [reload](reload.md) still
serve new code: Cairo has the threads it starts after a reload compare the
files with the disk), errors logged and not shown, `expose_php` off and
assertions compiled out.

## Values

- **Strict.** A key that is not a setting, a key written twice or a value
  of the wrong type is an error that names the line and the key:
  `cairo.yml:14: limits.max_reqests: no such setting (limits has drain, grace, ...)`.
- **The environment.** `${NAME}` and `${NAME:-default}` take a value from
  the environment, in any value. A name that is not set and has no default
  is an error, and `$$` writes a `$`. From 0.21 a default can hold names too:
  `${LISTEN:-${HOST:-127.0.0.1}:8000}`. Keep secrets in the environment,
  never in the file.
- **One document.** What follows a second `---` is an error (from 0.21;
  before, it was passed over).
- **Times** carry their unit: `5s`, `100ms`, `1m30s` (a bare `0` is zero).
  **Sizes** are bytes or `K`, `M`, `G`, as php.ini writes them.
- **Paths** are relative to the file's directory, wherever the server was
  started from.
- **Versions** are quoted: `php: "8.10"` is not `8.1`.

## Every setting

The setters of `http[]` and `grpc[]` are methods of the server, and the
others are [`Cairo\Config`](programs.md#settings)'s.

| Key | Default | What it sets (and its setter in code) |
|---|---|---|
| `cairo` | none | The Cairo the app runs on: `"0.21"` (the newest 0.21.x) or `"0.21.1"`. The CLI installs it; a runtime of another version warns |
| `php` | none | The PHP version, `"8.4"`. The CLI installs the runtime with it |
| `app.entry` | none | The file `cairo run` runs with no argument: `server.php`, `public/index.php` |
| `app.framework` | `none` | `none`, `laravel` or `symfony`: what the CLI sets up and writes into the app's Dockerfile |
| `app.mode` | `fibers` | `fibers`, `isolated` or `classic` ([Modes](modes.md); `mode()`) |
| `php_ini` | none: Cairo's defaults alone | The app's php.ini |
| `ini` | none | php.ini settings, after `php_ini`'s |
| `threads` | `auto`: one per CPU the process may use | PHP request threads (`threads()`) |
| `offload_threads` | `auto` | Threads for `offload()` jobs (`offloadThreads()`) |
| `limits.max_in_flight` | 0: none | Requests at once ([Overload](overload.md); `maxInFlight()`) |
| `limits.max_running` | 0: all | Isolated mode: how many threads run a request at a time ([Isolated mode](isolated-mode.md#many-threads-a-few-of-them-running); `maxRunning()`) |
| `limits.max_queue_wait` | 0: none | How long a request may wait for its turn (`maxQueueWait()`) |
| `limits.newest_first_after` | `100ms`; 0 keeps the order of arrival | When a queue serves its newest first (`newestFirstAfter()`) |
| `limits.max_requests` | 0: never | A thread is replaced after this many requests (`maxRequests()`) |
| `limits.max_memory` | none | A thread is replaced past this much memory (`maxMemory()`) |
| `limits.max_total_memory` | three quarters of the container's memory; 0: none | Fiber mode: once the PHP threads have this much together, [requests wait](overload.md#when-memory-is-almost-full) (`maxTotalMemory()`) (from Cairo 0.21) |
| `limits.time_slice` | `5ms` | [Time slices](time-slices.md); `0` for none (`timeSlice()`) |
| `limits.grace` | `30s` | How long a stop waits for the requests in flight (`--grace`) |
| `limits.drain` | `0` | After a stop signal, how long `/readyz` answers 503 before the stop (`--drain`) |
| `shared.names` | 1024 | How many names of a kind the threads may share ([Shared by every thread](concurrency.md#shared-by-every-thread); `sharedLimits()`) |
| `shared.value` | `1M` | The largest shared value, with its key |
| `shared.memory` | `64M` | All shared values together: memory outside PHP's `memory_limit` |
| `hooks` | all on | Which of PHP's waits suspend only their request ([Runtime hooks](runtime-hooks.md); `hooks()`): `sleep`, `sockets`, `connect`, `dns`, `curl`, `pgsql`, `extensions` and `loaded`, each `false` to turn it off, or `hooks: false` for none (from Cairo 0.21) |
| `non_blocking` | none | Extensions whose waits suspend only their request ([Non-blocking extensions](nonblocking.md#in-cairoyml); `nonBlocking()`): a name, or `name` with `concurrent`, `max` or `per_connection` (from Cairo 0.21) |
| `blocking` | none | Extensions whose waits hold the thread ([Turning it off](nonblocking.md#turning-it-off); `blocking()`) (from Cairo 0.21) |
| `http[].listen` | required | The address of an HTTP server; `new Http\Server()` with no address is the first |
| `http[].public_dir` | none | Files served before the routes (`publicDir()`) |
| `http[].static` | none | URL prefix to directory (`static()`) |
| `http[].compress` | off | `true`, or `encodings` (`zstd`, `gzip`, `br`), `min_bytes`, `types`, `skip_private` ([Compression](compression.md); `compress()`) |
| `http[].max_bodies` | 256M | The request bodies in memory at once ([HTTP server](http-server.md); `maxBodies()`) |
| `http[].timeouts` | header `10s`, idle `120s` | `read`, `write`, `header`, `idle` (`timeouts()`) |
| `http[].metrics` | off | `true` for `/metrics`, or a path ([Metrics](observability.md); `metrics()`) |
| `http[].health` | off | `true` for `/healthz` and `/readyz`, or `live` and `ready` paths (`health()`) |
| `http[].tls` | none | `cert` and `key` files ([HTTPS](https.md); `tls()`) |
| `http[].auto_tls` | none | `domains`, `cache`, `email`, `directory`: certificates from ACME (`autoTls()`) |
| `http[].redirect_http` | off | `true` for `:80`, or an address (`redirectHttp()`) |
| `grpc[].listen`, `grpc[].tls` | | A gRPC server and its TLS ([gRPC](grpc.md); `new Grpc\Server()` with no address is the first, `tls()`) |
| `diagnostics.slow_requests` | off | [Slow request log](slow-requests.md) (`slowRequests()`) |
| `diagnostics.heavy_routes` | off | [Heavy routes](heavy-routes.md) (`heavyRoutes()`) |
| `diagnostics.detect_blocking` | off | [Finding blocking code](blocking.md) (`detectBlocking()`) |
| `diagnostics.detect_leaks` | off | The leak detector (`detectLeaks()`) |
| `diagnostics.detect_races` | off | [Finding races](races.md) (`detectRaces()`) |
| `tracing` | off | `service`, `endpoint`, `sample` ([Tracing](observability.md); `tracing()`) |
| `admin.socket` | `auto` | The [admin API](admin-api.md)'s socket: `auto`, a path, or `false` for none (`off`, `no` and `0` too, in any case, from Cairo 0.19) |
| `build.extensions`, `build.pecl` | none | PHP extensions of the app's own runtime, which the CLI builds ([`cairo ext`](cairo-cli.md#extensions-and-native-functions)): PHP's own by name, PECL packages as `name` or `name-version` |
| `build.pie` | none | PIE packages: `package` (`vendor/name`), `version` (a Composer constraint) and `options` (of its configure, `--enable-x`, `--with-x=value`) |
| `build.folders` | none | Extensions in folders of the app: `path` (below the app's folder) and `options` |
| `build.apk` | none | Alpine packages that the static build needs for the extensions (the `-dev` and `-static` packages of their libraries) |
| `build.go`, `build.rust` | none | Native functions built into the app's own runtime ([Native functions](native-functions.md)) |

## Frameworks

The Cairo packages of the frameworks read the file the same way: the app is
served on the file's HTTP server, and what the file sets wins over their own
options.

- **Laravel** ([cairophp/laravel](https://github.com/cairophp/laravel) 0.5):
  its published `server.php` takes the file's server, and the file's
  `threads`, limits, `app.mode` and `public_dir` win over `config/cairo.php`.
  Octane's driver
  ([cairophp/laravel-octane](https://github.com/cairophp/octane)) does the
  same over Octane's options, in both modes.
- **Symfony**
  ([cairophp/symfony-runtime](https://github.com/cairophp/symfony-runtime)):
  `cairo run` in the app's directory serves `public/index.php` on the file's
  server, and the file wins over the runtime's options. With
  `app.mode: fibers` the app's sessions must be its requests' own.

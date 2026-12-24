# cairo.yml: an app's settings in one file

New in 0.18. `cairo.yml`, in the app's root, holds everything about an app
that is not its code: the Cairo and PHP it runs on, the file it serves, its
php.ini and PHP settings, the PHP threads, the limits, the servers and the
detectors. `server.php` keeps what is code: the routes, the gRPC services,
the middleware and the handlers. A file is optional: an app without one is
configured in `server.php` and with flags, as before.

```yaml
cairo: "0.19"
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

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = new App();   // starts from cairo.yml

// http() with no address is the file's first HTTP server.
$app->http()->get('/', fn (Request $req): Response => Response::text("hi\n"));

return $app;
```

`cairo init` of the [cairo CLI](cairo-cli.md) writes a `cairo.yml` and a
production `php.ini` for an app. `examples/config` in the Cairo repository is
a working app with one.

## Where it is read from

- `cairo serve` reads `cairo.yml` in the current directory, or the file that
  `--config FILE` or `CAIRO_CONFIG` names. With no file argument it serves
  `app.entry`. The runtime does not look in the directories above; the
  [CLI](cairo-cli.md) does, and names the file it found.
- `cairo php` in that directory starts PHP with the file's php.ini and its
  `ini:` settings, before its own `-d` options, when the file belongs to
  you or to root, and is a file (not a FIFO or a device) reached through a
  link only that you or root made (name another user's with
  `CAIRO_CONFIG`). `cairo admin` takes the socket from the same file under
  the same rule. The PHP that
  the script starts (`PHP_BINARY`) goes by the same file, and reads it
  under the same rule again: a file that someone else put in its place
  meanwhile is refused there too. A file that the script names in
  `CAIRO_CONFIG` for it is read as any named file.
- The binary run as PHP itself (installed as `php`, as in the images, or
  started with PHP's own arguments) reads only the file that
  `CAIRO_CONFIG` names, never one in the directory it runs in: `php -l`
  or a tool in a checkout you do not trust does not take that checkout's
  settings, as PHP's own command line takes no php.ini from there.
- A flag comes first, then the environment (`CAIRO_THREADS`,
  `CAIRO_TIME_SLICE`), then the file, then Cairo's default.
  `cairo serve --listen ADDR` is the address of the file's first HTTP server.
- A setting that the file and `server.php` both set stops the server, and
  the error names both places: set each thing in one place. Code that sets
  something only where the file does not asks `$app->configured('threads')`
  (a server's: `$http->configured('publicDir')`), and
  `$app->configured('http')` says that the file declares an HTTP server.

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
  is an error, and `$$` writes a `$`. Keep secrets in the environment, never
  in the file.
- **Times** carry their unit: `5s`, `100ms`, `1m30s` (a bare `0` is zero).
  **Sizes** are bytes or `K`, `M`, `G`, as php.ini writes them.
- **Paths** are relative to the file's directory, wherever the server was
  started from.
- **Versions** are quoted: `php: "8.10"` is not `8.1`.

## Every setting

| Key | Default | What it sets (and its `server.php` setter) |
|---|---|---|
| `cairo` | none | The Cairo the app runs on: `"0.19"` (the newest 0.19.x) or `"0.19.1"`. The CLI installs it; a runtime of another version warns |
| `php` | none | The PHP version, `"8.4"`. The CLI installs the runtime with it |
| `app.entry` | none | The file `cairo serve` serves with no argument: `server.php`, `public/index.php` |
| `app.framework` | `none` | `none`, `laravel` or `symfony`: what the CLI sets up and writes into the app's Dockerfile |
| `app.mode` | `fibers` | `fibers`, `isolated` or `classic` ([Modes](modes.md); `concurrency()`) |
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
| `limits.time_slice` | `5ms` | [Time slices](time-slices.md); `0` for none (`timeSlice()`) |
| `limits.grace` | `30s` | How long a stop waits for the requests in flight (`--grace`) |
| `limits.drain` | `0` | After a stop signal, how long `/readyz` answers 503 before the stop (`--drain`) |
| `http[].listen` | required | The address of an HTTP server; `http()` with no address is the first |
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
| `grpc[].listen`, `grpc[].tls` | | A gRPC server and its TLS ([gRPC](grpc.md); `grpc()`) |
| `diagnostics.slow_requests` | off | [Slow request log](slow-requests.md) (`slowRequests()`) |
| `diagnostics.heavy_routes` | off | [Heavy routes](heavy-routes.md) (`heavyRoutes()`) |
| `diagnostics.detect_blocking` | off | [Finding blocking code](blocking.md) (`detectBlocking()`) |
| `diagnostics.detect_leaks` | off | The leak detector (`detectLeaks()`) |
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
  `server.php` takes the file's server with `$http = $runtime->http($app)`,
  and the file's `threads`, limits, `app.mode` and `public_dir` win over
  `config/cairo.php`. Octane's driver
  ([cairophp/laravel-octane](https://github.com/cairophp/octane)) does the
  same over Octane's options, in both modes.
- **Symfony** ([cairophp/symfony-runtime](https://github.com/cairophp/symfony-runtime)):
  `cairo serve` in the app's directory serves `public/index.php` on the
  file's server, and the file wins over the runtime's options. With
  `app.mode: fibers` the app's sessions must be its requests' own.

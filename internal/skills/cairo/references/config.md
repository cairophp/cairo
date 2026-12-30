# cairo.yml and the admin API

`cairo.yml`, next to the app's code, holds everything about an app that is
not its routes: the Cairo and PHP versions it runs on, its entry file, its
php.ini and PHP settings, the PHP threads, the limits, the servers and the
detectors. `server.php` keeps the routes, services and handlers. The file
is read by the runtime (`cairo run`, `cairo serve`, `cairo php`) and by the
CLI.

## Where it is read from

- `cairo run` with no file runs `app.entry` of `cairo.yml` in the
  current directory. `--config FILE` or `CAIRO_CONFIG` names another.
  The runtime does not look in the directories above; the CLI does.
- A script (`cairo run`, `cairo php`) in that directory has the same php.ini and `ini:` settings,
  before its own `-d` (`-n` or `-c` leave the file's out), when the file
  is yours or root's; its `PHP_BINARY` children go by the same file. The
  binary run as `php` (the images) or with PHP's own arguments reads only
  the file `CAIRO_CONFIG` names, never the one in the current directory.
- `ini:` values are written quoted (one setting whatever the characters);
  numbers, sizes, `On`/`Off` and `E_` expressions stay bare; values from
  `${VAR}` are always quoted.
- Precedence: a flag, then the environment (`CAIRO_*`), then `cairo.yml`,
  then Cairo's default.
- A setting that both the file and `server.php` set stops the server with
  both places named: set each thing in one place. A framework's runner
  asks `Config::configured('threads')` before the servers start, or in an
  `App` file `$app->configured('threads')` (a server's: `$http->configured('publicDir')`)
  before it sets something itself; `Config::mode()` is the mode the handlers
  run in, whichever place set it; and `$app->configured('http')` says the
  file declares an HTTP server, which `$app->http()` returns.
- Laravel (cairophp/laravel 0.5, Octane) and Symfony (cairophp/symfony-runtime)
  do that: the app is served on the file's HTTP server, and what the file
  sets wins over `config/cairo.php`, Octane's options and the runtime
  options. Laravel's `server.php` takes the server with
  `$http = $runtime->http($app)`.

## The format

```yaml
cairo: "{{minor}}"             # the Cairo version the app runs on
php: "8.4"                     # the PHP version (always quote it: 8.10 is not 8.1)

app:
  entry: server.php            # or public/index.php
  framework: none              # none, laravel or symfony (the CLI's)
  mode: fibers                 # fibers, isolated or classic

php_ini: php.ini               # none: Cairo's defaults ONLY ($PHPRC and PHP's search are ignored)
ini:                           # php.ini settings, after php_ini's
  memory_limit: 256M
  date.timezone: UTC

threads: auto                  # or a number
offload_threads: auto

limits:
  max_in_flight: 0             # 0: no limit
  max_running: 0               # isolated mode: threads that run at a time; 0: all
  max_queue_wait: 5s
  newest_first_after: 100ms
  max_requests: 10000          # recycle a thread after it served this many
  max_memory: 256M             # recycle a thread past this
  max_total_memory: 1G         # fiber mode: requests wait once the PHP threads have this much together; default: 3/4 of the container's memory; 0: never
  time_slice: 5ms              # 0: a request computes until it waits
  grace: 30s                   # for the requests in flight at a stop
  drain: 5s                    # /readyz answers 503 for this long before

shared:                        # what the threads share by a name (Sync\Atomic, Sync\Map)
  names: 1024                  # of one kind
  value: 1M                    # one value with its key
  memory: 64M                  # all values; memory outside memory_limit

hooks:                         # all are on; name the ones to turn off, or `hooks: false` for none
  curl: true                   # sleep, sockets, connect, dns, curl, pgsql, extensions, loaded
non_blocking:                  # nonBlocking(): C extensions that Cairo does not list itself
  - my_ext                     # a name alone takes turns, the safe level
  - {name: my_client, per_connection: true}
  - {name: my_db, concurrent: true, max: 16}
blocking: [mongodb]            # blocking(): off the list, their waits hold the thread

http:
  - listen: ${PORT:-:8080}
    public_dir: public
    static:
      /assets: public/build
    compress: true             # or {encodings: [zstd, gzip, br], min_bytes: 1K, types: [...], skip_private: true}
    max_bodies: 64M            # the bodies in flight at once
    timeouts: {read: 30s, write: 30s, header: 10s, idle: 120s}
    metrics: true              # /metrics, or a path
    health: true               # /healthz and /readyz, or {live: ..., ready: ...}
    tls: {cert: cert.pem, key: key.pem}
    # auto_tls: {domains: [example.com], cache: storage/certs, email: ops@example.com}
    redirect_http: true        # :80, or an address

grpc:
  - listen: ":50051"
    tls: {cert: cert.pem, key: key.pem}

diagnostics:
  slow_requests: 1s
  heavy_routes: 50ms
  detect_blocking: 100ms
  detect_leaks: false
  detect_races: false          # true: the race detector, for development and CI

tracing:
  service: shop
  endpoint: http://otel-collector:4318
  sample: 0.1

admin:
  socket: auto                 # auto, a path, or false

build:                         # read by the CLI to build the app's runtime
  extensions: [soap, shmop]    # PHP's own that the release leaves out
  pecl: [apcu]                 # name, or name-version (apcu-5.1.28)
  pie:                         # Packagist packages of the type php-ext
    - package: phpredis/phpredis
      version: ^6.3            # a constraint; cairo.lock pins the version
      options: [--enable-redis-zstd]
  folders:                     # an extension in a folder of the app's
    - path: ext/billing        # relative to the app, as cairo.lock has it
  apk: [zstd-dev, zstd-static] # Alpine packages of the static libraries they need
  go: [example.com/geo@v1.2.3]
  rust: native/
```

- Strict: an unknown key, a key twice or a wrong type is an error with
  `cairo.yml:LINE: key: ...`. Fix the line it names.
- Times need their unit (`5s`, `100ms`, `1m30s`; a bare `0` is fine).
  Sizes are bytes or `K`, `M`, `G` (1024s), as php.ini writes them.
- `${NAME}` and `${NAME:-default}` take values from the environment; a
  name that is not set and has no default is an error. A default can hold
  names: `${LISTEN:-${HOST:-127.0.0.1}:8000}`. `$$` writes `$`. One document
  a file: no second `---`.
  Use it for addresses and secrets, never write a secret in the file.
- Relative paths are relative to the file's directory.
- `ini:` may not set `max_execution_time` or `max_input_time`: Cairo's
  deadline is `Middleware::timeout()`.

## server.php with a cairo.yml

```php
<?php
declare(strict_types=1);

use Cairo\Http\{Request, Response, Server};

$http = new Server();                   // the first HTTP server of cairo.yml
$http->get('/', fn (Request $req): Response => Response::text('hi'));
$http->serve();
```

`new Server(':9100')` is the file's server on that address with its
settings, or a new one. A server of the file that `server.php` never makes is
not served, and the log says so. In an older file `new Cairo\App()` starts
from cairo.yml, and `$app->http()` is `new Server()`.

Do not call a setter the file sets (`Config::threads()`, `compress()`, ...):
the server refuses to start.

## The admin API

A server with a `cairo.yml` listens on a Unix socket for the admin API,
in a directory that only its user may use (`$XDG_RUNTIME_DIR/cairo`, or
`/tmp/cairo-<uid>`). From the app's directory:

```sh
cairo admin info        # version, PHP, pid, entry, mode, servers
cairo admin stats       # threads, busy, in flight, restarts, recycled, reloads
cairo admin config      # cairo.yml, the php.ini in use, the flags given
cairo admin reload      # as SIGUSR1
cairo admin drain       # /readyz answers 503, the server goes on
cairo admin stop        # as SIGTERM, with the drain
cairo admin logs -f     # the last 1,000 log lines, then the new ones
```

`--admin-socket PATH|auto|off` overrides `admin.socket` (`off`, `no`, `false`
and `0`, in any case, are none there and in the file); a server without
a `cairo.yml` has no socket unless that flag asks for one. In a container,
run `cairo admin ...` inside it (`docker exec`). Go code reaches the API
with the package `github.com/cairophp/cairo/admin`.

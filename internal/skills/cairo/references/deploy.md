# Install, configure, deploy, operate

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/cairophp/cairo/main/install.sh | bash          # newest PHP (8.6)
curl -fsSL https://raw.githubusercontent.com/cairophp/cairo/main/install.sh | CAIRO_PHP=8.4 CAIRO_VERSION=v{{version}} bash
curl -fsSL https://raw.githubusercontent.com/cairophp/cairo/main/install.sh | CAIRO_LIBC=gnu CAIRO_PHP=8.5 bash  # glibc + dev kit
cairo version
```

`cairo version` prints the release on its first line; read only that line
in a script: a release's binary names the profile its PHP was compiled with
on the next (`PHP profile:`), and a builder's binary lists its modules and
extensions after it.

Linux on amd64/arm64 only. PHP 8.3, 8.4, 8.5, 8.6 builds; prefer 8.4+ (on
8.3 opcache's restart cannot be seen coming and reloaded threads skip
opcache). macOS/Windows: develop in Docker with the code mounted (restart
the container after edits, or use `serve server.php --watch`).

The release binary has: bcmath bz2 calendar ctype curl date dom exif
fileinfo filter gd gmp hash iconv intl json mbstring mysqli mysqlnd openssl
pcntl (scripts only) pcre PDO pdo_mysql pdo_pgsql pdo_sqlite posix random
session SimpleXML sockets sodium sqlite3 tokenizer xml xmlreader xmlwriter
zip zlib, and OPcache (the tracing JIT on by default where built in). It
cannot load extensions (`dl()` off, static musl). `cairo run -m` lists them.

## More extensions

| Need | Use |
|---|---|
| One static file, or an image of it (scratch) | the CLI: `cairo ext add` (PHP's own, `--pecl`, `--pie`, `--folder`), then `cairo build`, or `cairo docker [--scratch]` ([cli.md](cli.md)); by hand, the builder: `cairo-build --extensions /app/cairo.lock` ([native.md](native.md#php-extensions-in-the-static-binary)), or `Dockerfile.static` with `EXTRA_EXTENSIONS`, `PECL_EXTENSIONS` (`name-version=sha256`), `APK_PACKAGES` |
| Container, PECL/core extensions (redis, imagick, mongodb...) | the same pins on the Debian image: `cairo build --debian`, `cairo docker --debian`; by hand, native image `ghcr.io/cairophp/cairo:{{minor}}-php8.5-trixie` + `docker-php-ext-install` / `pecl install` (as root, then `USER cairo`) |
| A VM/server with glibc ≥ 2.38 (Debian 13, Ubuntu 24.04, RHEL 10) | glibc binary (`CAIRO_LIBC=gnu`) + its dev kit (`phpize`, `php-config` in `/opt/cairo/phpA.B`) |
| A Zend extension (Xdebug), or one shipped only as a `.so` (ionCube) | the native image or the glibc binary, which load it as a file (ZTS build for that PHP) |

Extensions must be thread-safe (ZTS). In the native image, `php` is the
official image's CLI: run app commands as `cairo run ...` (or
`docker run my-app php artisan ...`, where `php` is cairo's argument). The
`php` image lacks mbstring, intl, gd, zip, bcmath, pcntl, mysqli, PDO MySQL
until you add them.

## Images

```dockerfile
FROM composer:2 AS vendor
WORKDIR /app
COPY composer.json composer.lock ./
RUN composer install --no-dev --no-scripts --prefer-dist --optimize-autoloader

FROM ghcr.io/cairophp/cairo:{{minor}}
COPY --chown=cairo:cairo . /app
COPY --from=vendor --chown=cairo:cairo /app/vendor /app/vendor
```

- Tags: `{{minor}}` (newest {{minor}}.x, newest PHP), `{{minor}}-php8.4`, `{{version}}`,
  `{{version}}-php8.4` (frozen), `latest`/`php8.4` (avoid). Pin `{{minor}}` or
  `{{minor}}-php8.6`.
- Runs the app in `/app` as user `cairo` (uid 1000): `cairo.yml`'s
  `app.entry`, else `server.php`. The image's command is `serve`, which runs
  a file that makes its own servers as `cairo run` does.
  Other command: `docker run my-app run --threads 4 app/server.php`.
- The server must listen on `:8080`, not `127.0.0.1`: in `cairo.yml`,
  `listen: ${CAIRO_LISTEN:-127.0.0.1:8000}` and `ENV CAIRO_LISTEN=:8080` in
  the image (what `cairo docker` of the CLI writes).
- The images also have the binary as `cairo-runtime`, the name the CLI
  (cairophp/cli) gives it.
- Ports below 1024 need `USER root`; `-p 80:8080` does not.
- `/usr/local/bin/php` links to cairo: `docker run --rm my-app php artisan migrate --force`.
- A CPU limit (`--cpus=2`, a Kubernetes CPU limit) sets the default thread
  count: one request thread and one offload thread per CPU of the limit,
  rounded up, 2 at least (`--cpus=2` on a 12-CPU host: 2 + 2). Not seen: a
  Kubernetes CPU *request* without a limit, CPU shares, and memory. Each
  thread boots the app, so where memory is short set `threads()`/`--threads`
  lower. Cairo 0.16.0 and older counted the machine's CPUs: set the number
  there. Do not read `/sys/fs/cgroup/cpu.max` yourself.
- Stop timeout ≥ `--drain` + `--grace` (30 s default):
  `docker stop -t 35`, `terminationGracePeriodSeconds`.

## php.ini

`--php-ini FILE|DIR`, else `CAIRO_PHP_INI`, else, with a `cairo.yml`, its
`php_ini` or none at all (no `PHPRC`, no search), else `PHPRC`, else PHP's
search (never the current directory). A `cairo.yml`'s `ini:` settings come
after the php.ini ([config.md](config.md)). Without one: errors logged, not
displayed.

```ini
; php.ini for production
memory_limit = 256M              ; for each request, as under PHP-FPM
post_max_size = 25M
upload_max_filesize = 20M
display_errors = Off
```

`max_execution_time`/`max_input_time` are forced off for the server; use
`Middleware::timeout()`. `mysqlnd.collect_statistics` is off unless `php.ini`
turns it on (its counters take a process-wide lock). PHP's log lines go to Cairo's stderr log with
`source=php` unless `error_log` names a file. `CAIRO_OPCACHE=0` disables
opcache; `opcache.jit = disable` turns the JIT off. From PHP 8.4 the default
is `opcache.jit = 1054` (the tracing JIT with no locals in registers): do not
set `opcache.jit = tracing` or `on` in an app's `php.ini`, PHP 8.4 to 8.6 can
then hand a `catch` a stale local after a built-in function throws
(php-src#24445).

`open_basedir` can list the app's folders alone: the server needs no entry
for its own PHP files, for the uploads it keeps or for `php.ini`
(`$file->contents()` reads under the setting, so move the upload first).
A TLS client's `local_cert` and `local_pk` (a stream's `ssl` options,
`Cairo\Net\dial()`), the `cert` and `key` of `Cairo\Net\listen()` and
`Cairo\Grpc\Client` and that client's `protos` are read from inside the
setting alone, and a relative name among them from the working directory of
the code. It is a safety net, as under PHP: the folders and files that
`server.php` declares for the server itself are not held to it.
`disable_functions` can list the names that guides for a hardened php.ini
give (`exec`, `proc_open`, `chdir`, `chmod`, `ini_set`, `ini_restore`,
`error_log`, `parse_ini_file` and the like): the server's own PHP code calls
none of them. `$file->moveTo()` is `move_uploaded_file()`, so keep that one
enabled where the app moves uploads. For any other name on the list, read the
server's log at its start: it has a warning for each listed function that
Cairo's own PHP code calls, with the classes that call it (`function=...
"called by"=...`), and a request that reaches such a call ends with "Call to
undefined function".

## Threads and memory

- `Config::threads(n)` / `--threads`: request threads (default one per CPU
  the process may use: the machine's, or a container's CPU limit).
  Fiber mode: follow CPUs (1 to 1.5 per core). Isolated/classic: threads =
  concurrent requests; start at ~4 per core for I/O-heavy apps and watch
  p99.
- `Config::offloadThreads(n)`: CPU jobs, as many as the request threads by default. Named, they boot the
  app at the start; unnamed, each boots it at its first job.
- Memory: in fiber mode each request has `memory_limit` for itself, and one
  that passes it gets a 500 alone. Give the container a memory limit:
  requests wait once the PHP threads have 3/4 of it together
  (`limits.max_total_memory`, `Config::maxTotalMemory('1G')`; 0: never). In
  isolated and classic mode worst case ≈ threads × `memory_limit`, and
  passing it ends the thread, which is replaced.
- `Config::maxInFlight(requests: 500)`: cap requests per thread; extra
  requests wait in Go.
- `Config::maxRunning(threads: 4)` (isolated mode, off by default): with many
  threads for the requests that wait, at most that many run a request at a
  time (about the number of CPUs); a thread that waits gives its place away. For
  apps whose requests mostly compute and sometimes wait long: the fast
  requests keep their speed and their p99. Leave it off where every request
  waits a while and computes little: there it costs throughput at full load.
- Overload (more requests than the server can run): requests wait for a
  thread (isolated/classic) or for a place of `maxInFlight()` (fiber mode).
  `Config::newestFirstAfter(0.1)` (the default): once the oldest has waited
  that long, the newest goes first, so the clients that are still there get
  answers, and every fourth turn stays the oldest's as long as no client
  gives up; `0` keeps arrival order. `Config::maxQueueWait(2.0)` (off by
  default): a request that waited that long gets a 503 with `Retry-After`
  (gRPC: UNAVAILABLE) and is not run. In fiber mode set `maxInFlight()` for
  both to apply. A request whose client left while it waited is never run.
  **Set `maxQueueWait()` in production**: 1 to 3 s for pages and APIs,
  below the shortest timeout in front of the server (client, load balancer,
  proxy), not below about ten times a usual request. Without it a
  request that loses its place under overload waits for one of the oldest's
  turns (a p99 of seconds beside a fine median), and as long as the
  overload lasts where many clients give up; with it it gets a 503 in time. Do not turn newest-first off to fix a p99: with
  clients that keep coming, arrival order answers almost nobody.
- `Config::maxRequests(10_000)`, `Config::maxMemory('256M')`: recycle a thread after n
  requests or when `memory_get_usage()` passes the limit; no request is
  cut. Frequent `php thread not recycled yet` logs mean very long requests
  (streams, sockets) outlive the limits.
- Huge pages: the server asks the kernel for 2 MiB pages for opcache's
  memory, the compiled scripts and the JIT's code (6% less CPU for a
  Laravel request, 2 to 3% for Symfony), at a few MiB more memory in
  use, and runs its code (Cairo's and PHP's) from a copy on such pages (1
  to 4% less CPU on every page), at the code's size in memory for each
  server (28 MiB of the static binary). It needs transparent huge pages at
  `madvise` or `always` on the host
  (`/sys/kernel/mm/transparent_hugepage/enabled`; a container has its
  host's setting), and Linux 6.1 for opcache's memory; otherwise nothing
  changes. Off: `--huge-pages=false` or `CAIRO_HUGE_PAGES=off`, also to
  profile or trace the server: a tool that finds code by its file (`perf`,
  an eBPF profiler such as Parca or Pyroscope, a uprobe or `bpftrace` on a
  function of the binary) finds none for code that moved, and a security
  agent that reports executable memory with no file reports the copy.
- Scheduling: the server runs its threads under Linux's batch policy
  (`SCHED_BATCH`, no privilege needed), so that Go's threads, which wake
  for every request and every answer, wait for a free CPU instead of
  interrupting PHP: 3 to 10% more requests a second on 2 CPUs at full load,
  2 to 10% less CPU a request. It costs what Go answers alone
  while every CPU runs PHP (a static file, a cached answer, a native route,
  a health check), which waits up to a few milliseconds there. A policy
  set from outside (`chrt`, systemd's `CPUSchedulingPolicy=`) is kept, a
  sandbox that refuses is logged and nothing changes, and a program the
  app starts inherits the policy (`chrt -o 0 program` for the normal one).
  Off: `--sched-batch=false` or `CAIRO_SCHED_BATCH=off`.
- `GOMAXPROCS` and `GOGC` (400) are tuned automatically when unset.

## Reload and stop

```sh
cairo run --watch server.php                       # dev: new code on file change (250 ms poll)
cairo run --watch-path src --watch-path config server.php
kill -USR1 <pid>                                   # new code in place, the same process id
cairo run --grace 30s --drain 5s server.php        # SIGTERM: /readyz 503 for 5 s, then 30 s for in-flight
```

- A program runs once, so new code needs a new start: the requests in
  flight are answered, `serve()` returns, the code after it runs, and the
  process begins again in place. **Until it listens again (the boot of the
  app) new connections are refused**: in production have two instances behind
  a proxy or rolling deploys, and restart one at a time.
- Code that fails at the start ends the process (status 255) after a
  `SIGUSR1`: check it before (`cairo run -l server.php` finds a parse error
  of that file, CI the rest). Under `--watch` it waits for the next change.
- A file that returns a `Cairo\App` (the older way) reloads with no
  connection refused: a trial thread runs the new code first, and code that
  fails changes nothing. Changed routes or servers need a restart there too:
  `--watch` does it, `SIGUSR1` refuses them.
- With a `cairo.yml`, `cairo admin reload|drain|stop|stats|logs -f` from the
  app's directory does the same through the admin socket.
- `--watch` looks at `*.php`, `*.twig`, `*.yaml`, `*.yml`, `.env*`,
  `composer.lock` under the app dir (not `vendor`, `node_modules`,
  `storage`, `var`, dot dirs).

## Observability

```php
$ops = (new Http\Server('127.0.0.1:9100'))->metrics()->health();   // Prometheus + /healthz, /readyz, no PHP
go(fn () => $ops->serve());
Config::tracing(service: 'orders');                   // OTLP over HTTP; OTEL_* env vars work
Config::slowRequests(1.0);                            // where a slow request's time went
$http->use(Middleware::accessLog());                  // or log in the proxy
```

Metrics: `cairo_http_request_duration_seconds` (method, route, status),
`cairo_grpc_call_duration_seconds`, `cairo_php_*`, Go runtime, process.
Logs: structured `time=... level=... msg=...` lines on stderr.

### Datadog and other tracing extensions (ddtrace, Xdebug, Blackfire...)

They load like any extension (native image or glibc binary, ZTS build).
Cairo 0.16.0 and older could not run Datadog's tracer with tracing on
(Cairo held 5 of PHP's 6 reserved pointers): upgrade, do not work around.
For a span per request only, prefer `Config::tracing()` (OTLP; a Datadog
Agent takes OTLP).

ddtrace by mode (checked with 1.27.2):

| Mode | Setup | What arrives |
|---|---|---|
| classic | none | one trace per request, as under PHP-FPM (`web.request`, `GET /index.php`, URL, status, PDO spans) |
| fibers, isolated | none from Cairo {{version}} on: Cairo opens the root span itself | one trace per HTTP request (`web.request`, the route's pattern as resource, the status), gRPC call (`grpc.server`, `Service/Method`, `rpc.grpc.status_code`) and handler that Go calls (`cairo.handler`, its name), with the spans of its `async()` tasks in it; requests side by side on a thread do not mix |

Recommended in `php.ini` all the same: `datadog.trace.generate_root_span = 0`
and `datadog.trace.auto_flush_enabled = 1`. Cairo sets both as a thread
starts, but by then the tracer has made a root span for the thread's own
PHP request, which arrives as one stray trace per thread.

Do not open a span per request by hand (older Cairo needed it): it would
sit below Cairo's. A framework's integration (Laravel, Symfony) names the
resource on the same root span.

Known limits, the tracer's own: a span that one of its integrations makes
(`PDO`, `curl_exec`, `Redis`, a controller) is skipped when the same
function is already running in another fiber of the thread, so under load
some are missing (1 of 6 overlapping calls arrived; spans made with
`\DDTrace\install_hook()` all arrive). A trace that a gRPC client began is
not continued (its metadata does not reach PHP). The profiler and appsec were not run; other tracers
were not run (they see one PHP request per thread outside classic mode).

## Commands and workers

```sh
cairo run artisan migrate --force
cairo run bin/console messenger:consume async
cairo run artisan queue:work            # SIGTERM finishes the current job
cairo run composer.phar install --no-dev
cairo run -d memory_limit=512M report.php
```

One process per worker; scale with the supervisor. `go()` in a script
overlaps waits (each task its own connection). A worker that belongs to the
server can be a `go()` task in `server.php` instead: it runs once, and the
process ends when it fails.

## Production checklist

- [ ] Image pinned to a minor (`{{minor}}`), runs as `cairo`; stubs `^{{minor}}`.
- [ ] HTTPS via `tls()`/`autoTls()` (cert dir on a volume) or a TLS-ending proxy.
- [ ] `Middleware::timeout()` on every server; `->noTimeout()` only on streams/sockets.
- [ ] `timeouts()` and `maxBodies()` fit the app; `php.ini` body limits fit the forms.
- [ ] `metrics()`/`health()` on a private address; gRPC `reflection()` off on public ports.
- [ ] Threads sized for the mode; the container has a memory limit (fiber mode), or `memory_limit` × threads fits the machine (isolated, classic).
- [ ] `maxRequests()`/`maxMemory()` if anything leaks.
- [ ] `detectBlocking()`, `detectLeaks()`, `heavyRoutes()` used in staging, off in production; `cairo run --race` in CI only.
- [ ] Secrets from the environment; `display_errors` off.
- [ ] A supervisor restarts the process (one process, many threads; a C crash takes all).
- [ ] Stop timeout ≥ drain + grace; `--drain` behind a load balancer.

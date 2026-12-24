# Cairo

**A modern runtime for PHP.** Cairo is one binary with PHP inside. It serves
your app over HTTP, gRPC and WebSockets, runs your commands and workers, and
is non-blocking for network I/O like database queries and API calls.

[Website](https://cairophp.github.io/docs/) ·
[Guides](https://github.com/cairophp/docs/blob/main/guides/README.md) ·
[Laravel](https://github.com/cairophp/laravel) ·
[Symfony](https://github.com/cairophp/symfony-runtime) ·
[Benchmarks](https://github.com/cairophp/benchmarks) ·
[Changelog](CHANGELOG.md)

![A PHP file with sleep(1) in its only route is served on one PHP thread. Fifty requests sent at once are all answered in 1.076 seconds.](.github/assets/demo.gif)

Every request runs in its own PHP Fiber. When it waits, its thread runs the
others, so one PHP thread can hold thousands of requests at once, and your
code stays ordinary PHP.

- **Run what you have:** Laravel, Symfony, PSR-15 apps, and WordPress or
  plain scripts with a fresh PHP request each time, as under PHP-FPM.
- **Do things at the same time:** `async()`, `await()`, channels and
  deadlines, and `offload()` for heavy work on other threads.
- **Use Go and Rust from PHP:** write a function in either and call it like
  a PHP function. It can call your PHP back.
- **Ship one file:** the web server, PHP, opcache and the extensions are in
  one static binary, with HTTPS, metrics and reloads without downtime.

## Try it

Save this as `server.php`:

```php
<?php
use Cairo\Http\Response;

$app = new Cairo\App();
$app->threads(1);   // one PHP thread

$app->http(':8080')->get('/', function () {
    sleep(1);       // as slow as a call to another API
    return Response::text("hello\n");
});

return $app;
```

Run it with Docker, on Linux, macOS or Windows:

```sh
docker run --rm -p 8080:8080 -v "$PWD":/app ghcr.io/cairophp/cairo:0.19
```

Then send it 50 requests at once from another terminal. They take about one
second together, not 50:

```sh
time (seq 50 | xargs -P50 -I{} curl -s localhost:8080 | sort | uniq -c)
```

From here, follow [Your first app](https://github.com/cairophp/docs/blob/main/guides/first-app.md),
or bring your [Laravel](https://github.com/cairophp/docs/blob/main/guides/laravel.md),
[Symfony](https://github.com/cairophp/docs/blob/main/guides/symfony.md) or
[WordPress](https://github.com/cairophp/docs/blob/main/guides/wordpress.md) app.

> Status: v0.19.0. The PHP API may still change before 1.0:
> [Stability](https://github.com/cairophp/docs/blob/main/stability.md) says what a release may change, and
> [CHANGELOG.md](CHANGELOG.md) lists what changed.

## A larger example

Cairo is also a PHP application server: you declare HTTP and gRPC servers in
PHP, and Go does the networking.

```php
<?php // server.php
use Cairo\App;
use Cairo\Http\{Request, Response};
use function Cairo\{sleep, offload};

$app = new App();
$app->threads('auto');          // request threads; each runs many fibers
$app->offloadThreads('auto');   // CPU threads for Cairo\offload()

$http = $app->http(':8080');
$http->get('/hello/{name}', fn (Request $r) => Response::text("Hello {$r->param('name')}\n"));
$http->get('/slow', function (): Response {
    sleep(1);                    // only this fiber suspends
    return Response::json(['ok' => true]);
});
$http->get('/report', fn () => Response::json(offload('buildReport', 2026)));  // CPU work, other threads

$grpc = $app->grpc(':9000')->proto(__DIR__ . '/proto/helloworld.proto');
$grpc->service('helloworld.Greeter', Greeter::class);

return $app;
```

```sh
cairo serve server.php
cairo serve server.php --watch   # development: the new code is live when a file changes
```

The same binary is PHP's command line, so an image needs no second PHP for
`artisan`, `bin/console` or Composer
([PHP command line](https://github.com/cairophp/docs/blob/main/cli.md)):

```sh
cairo php artisan migrate
```

## Install

Cairo ships as one static binary for Linux on amd64 and arm64, with PHP 8.6,
opcache and the extensions built in. Nothing else is needed at run time, not even
libc. Each release also has a binary and an image for PHP 8.3, 8.4 and 8.5
(`cairo-php8.4-linux-amd64`, `ghcr.io/cairophp/cairo:0.19-php8.4`). This installs the latest release into `/usr/local/bin`, after checking
it against the release's `SHA256SUMS` and, where a current GitHub CLI (`gh`) is
there, against the release's attestation (`CAIRO_REQUIRE_ATTESTATION=1` requires it;
a release after 0.18.0 that shows no attestation is refused either way):

```sh
curl -fsSL https://raw.githubusercontent.com/cairophp/cairo/main/install.sh | bash
```

Or take the binary from the [releases page](https://github.com/cairophp/cairo/releases)
yourself. In a container, and on macOS and Windows through Docker, use the
[official image](https://github.com/cairophp/docs/blob/main/docker.md):

```dockerfile
FROM ghcr.io/cairophp/cairo:0.19
COPY --chown=cairo:cairo . /app
```

```sh
docker build -t my-app . && docker run -p 8080:8080 my-app   # runs: cairo serve server.php
```

It runs on Linux (amd64 and arm64); see
[supported platforms and known limitations](https://github.com/cairophp/docs/blob/main/install.md). To build it
yourself, see [Building](https://github.com/cairophp/docs/blob/main/building.md). For your IDE and PHPStan, add the
[stubs package](https://github.com/cairophp/docs/blob/main/ide.md).

## What runs on it

- **An app written for Cairo:** a `server.php` like the one above, in fiber
  mode: every request in its own fiber, with `async()`, channels, deadlines
  and `offload()`.
- **Laravel:** [cairophp/laravel](https://github.com/cairophp/laravel), a
  runtime with one booted app per thread and a world per request, or
  [cairophp/laravel-octane](https://github.com/cairophp/octane), a driver
  for Laravel Octane.
- **Symfony:** [cairophp/symfony-runtime](https://github.com/cairophp/symfony-runtime)
  serves the app's own front controller.
- **PSR-15 apps, and code that is not fiber-safe:** [isolated mode](https://github.com/cairophp/docs/blob/main/isolated-mode.md)
  gives each request a thread of its own for its length.
- **WordPress and other script apps:** [classic mode](https://github.com/cairophp/docs/blob/main/classic.md) runs
  a PHP request for each HTTP request, as PHP-FPM does; `cairo serve` on a
  folder needs no `server.php`.

PHP's own functions wait without holding their thread (streams, PDO MySQL
and PostgreSQL, curl, `sleep()`), and so do the C extensions that were
measured, once they are loaded
([extensions and other waits](https://github.com/cairophp/docs/blob/main/nonblocking.md)).

## Documentation

The user documentation is in [cairophp/docs](https://github.com/cairophp/docs),
and as a site at [cairophp.github.io/docs](https://cairophp.github.io/docs/):

- **How it works:** [How Cairo works](https://cairophp.github.io/docs/how-cairo-works.html)
  follows a request through the process, step by step, and the
  [design doc](https://claude.ai/artifact/PBihYMjib8P4eh56BboTPa) says why
  things are the way they are
- **Guides:** [sixteen tutorials](https://github.com/cairophp/docs/blob/main/guides/README.md) that build a service
  step by step, from a first app to Laravel, Symfony, WordPress, gRPC and a
  server in production
- **Start:** [install](https://github.com/cairophp/docs/blob/main/install.md), [Docker](https://github.com/cairophp/docs/blob/main/docker.md),
  [adding PHP extensions](https://github.com/cairophp/docs/blob/main/extensions.md), [PHP command line](https://github.com/cairophp/docs/blob/main/cli.md),
  [how it works](https://github.com/cairophp/docs/blob/main/how-it-works.md), [stability](https://github.com/cairophp/docs/blob/main/stability.md),
  [upgrading](https://github.com/cairophp/docs/blob/main/upgrading.md)
- **API:** [every class and function](https://github.com/cairophp/docs/blob/main/api.md),
  [the command line](https://github.com/cairophp/docs/blob/main/command-line.md)
- **Serving:** [HTTP server](https://github.com/cairophp/docs/blob/main/http-server.md), [HTTPS and HTTP/2](https://github.com/cairophp/docs/blob/main/https.md),
  [gRPC](https://github.com/cairophp/docs/blob/main/grpc.md), [middleware](https://github.com/cairophp/docs/blob/main/middleware.md),
  [response cache](https://github.com/cairophp/docs/blob/main/response-cache.md), [compression](https://github.com/cairophp/docs/blob/main/compression.md),
  [streaming and Server-Sent Events](https://github.com/cairophp/docs/blob/main/streaming.md),
  [WebSockets and topics](https://github.com/cairophp/docs/blob/main/websockets.md), [the Mercure hub](https://github.com/cairophp/docs/blob/main/mercure.md),
  [TLS](https://github.com/cairophp/docs/blob/main/tls.md)
- **Concurrency:** [the three modes](https://github.com/cairophp/docs/blob/main/modes.md),
  [context and deadlines](https://github.com/cairophp/docs/blob/main/context.md),
  [async, await and offload](https://github.com/cairophp/docs/blob/main/concurrency.md),
  [request state](https://github.com/cairophp/docs/blob/main/context-values.md), [runtime hooks](https://github.com/cairophp/docs/blob/main/runtime-hooks.md),
  [extensions and other waits](https://github.com/cairophp/docs/blob/main/nonblocking.md),
  [finding blocking code](https://github.com/cairophp/docs/blob/main/blocking.md)
- **Data and I/O:** [MySQL and MariaDB](https://github.com/cairophp/docs/blob/main/mysql.md), [PostgreSQL](https://github.com/cairophp/docs/blob/main/postgresql.md),
  [connection pools](https://github.com/cairophp/docs/blob/main/pools.md), [`Cairo\Net`](https://github.com/cairophp/docs/blob/main/net.md)
- **Native code:** [native functions: Go code that PHP calls](https://github.com/cairophp/docs/blob/main/native-functions.md),
  [native routes: HTTP routes that Go or Rust answers](https://github.com/cairophp/docs/blob/main/native-routes.md),
  [the wire format between Go and PHP](https://github.com/cairophp/docs/blob/main/wire-format.md)
- **Running applications:** [isolated mode](https://github.com/cairophp/docs/blob/main/isolated-mode.md),
  [classic mode](https://github.com/cairophp/docs/blob/main/classic.md),
  [PSR-15, Symfony and Laravel](https://github.com/cairophp/docs/blob/main/frameworks.md),
  [compatibility](https://github.com/cairophp/docs/blob/main/compatibility.md), [reloading the code](https://github.com/cairophp/docs/blob/main/reload.md),
  [thread supervision](https://github.com/cairophp/docs/blob/main/supervision.md),
  [metrics, health probes and tracing](https://github.com/cairophp/docs/blob/main/observability.md)
- **Tooling:** [IDE and static analysis](https://github.com/cairophp/docs/blob/main/ide.md),
  [building Cairo and PHP settings](https://github.com/cairophp/docs/blob/main/building.md)

`examples/` has a runnable app for each feature.

## Building

```sh
make static         # dist/cairo: one static binary, built in Docker
make php            # or natively: a ZTS PHP into /opt/php-zts, once
make build          # bin/cairo
make test
```

[Building](https://github.com/cairophp/docs/blob/main/building.md) has the details, the extensions and the PHP
settings; [AGENTS.md](AGENTS.md) has the test setup.

## License

Cairo is licensed under the [Apache License 2.0](LICENSE).

Cairo's SAPI is adapted from PHP's embed SAPI (PHP License 3.01) and follows
FrankenPHP (MIT) in places; `third_party/NOTICES` has both licenses. The static
binary also links PHP, its extensions and their libraries, under their own
licenses.

**The binary contains the [Mercure hub](https://github.com/dunglas/mercure),
which is AGPL-3.0, not Apache-2.0.** It serves `$http->mercure()`. That
makes a `cairo` binary built in the default way, the releases and the
official image among them, a combined work that carries the AGPL-3.0's
duties: `third_party/NOTICES` says what that means. `make build
TAGS=nomercure` builds a binary without the hub and without any AGPL code.

## Contributing

Reports, questions and pull requests are welcome:
[CONTRIBUTING.md](CONTRIBUTING.md) says how to help and how to test a change,
and [AGENTS.md](AGENTS.md) describes the code, for people and coding agents
alike. To report a security problem, see [SECURITY.md](SECURITY.md).

Benchmarks against PHP-FPM, FrankenPHP, RoadRunner, Swoole and others, and the
log of every performance change with its measured effect, are in
[cairophp/benchmarks](https://github.com/cairophp/benchmarks).

## Layout

```
cmd/cairo/            the binary (serve, php, gen, admin, version)
config/               cairo.yml: read and checked, for the runtime and the CLI
admin/                the admin API's types and client (the CLI's way to a running server)
codegen/              cairo gen: PHP classes and clients from .proto files (the CLI's too)
internal/core/        the core engine: embedded PHP (C bridge), PHP threads, the scheduler's loop, the queues between Go and PHP, the goroutines of Go operations, offload pool
internal/core/php/    the core's PHP side (embedded in the binary); runtime.php is what every PHP thread runs
internal/wire/        the binary format of what crosses between Go and the PHP threads
internal/spec/        the server declaration sent by server.php
internal/sapi/        the extensions next to the embedded PHP: runtime hooks, non-blocking waits, clients, diagnostics
internal/httpserver/  net/http server built from the declaration: routes, cache, compression, streams, WebSockets
internal/grpcserver/  grpc-go server, proto compilation, health, reflection
internal/pbwire/      a gRPC message between protobuf's bytes and PHP's array
internal/duplex/      the two ends of a stream as PHP has them (gRPC streams, streamed answers, WebSockets)
internal/middleware/  Go middleware declared from PHP (HTTP and gRPC)
internal/servertls/   certificates of a declared server: files, or ACME
internal/cachetag/    tags of cached responses, for Cairo\Cache::purge()
internal/telemetry/   metrics (Prometheus), traces (OpenTelemetry) and readiness, as server.php declared them
internal/mercurehub/  the Mercure hub of $http->mercure() (AGPL-3.0; left out with TAGS=nomercure)
internal/filewatch/   tells cairo serve --watch when the code of the app changes
php/                  the PHP side of the extensions, one file per concern (embedded in the binary)
examples/             a runnable app for each feature, which the end-to-end tests serve:
                      greeter (HTTP + gRPC), isolated, classic, frameworks, worlds, streaming,
                      websocket, mercure, compress, cache, pool, nonblocking, blocking, deadline,
                      supervise, reload, observability, https, cli and more

stubs/                Cairo's PHP API as stubs for IDEs (generated by scripts/stubs.php)
test/                 end-to-end tests
third_party/NOTICES   licenses of code Cairo adapts (PHP embed SAPI, FrankenPHP) and links in (the Mercure hub, AGPL-3.0)
AGENTS.md             how to build, test and change Cairo (CLAUDE.md points here)
install.sh            installs the release binary for this machine
Dockerfile.image      the official image, built from a release's binaries
Dockerfile.native     the native image, which loads extensions built with the PHP image's tools
CONTRIBUTING.md       how to help, and how to test a change
CODE_OF_CONDUCT.md    how we treat each other here
SECURITY.md           how to report a vulnerability
CHANGELOG.md          what changed in each release
LICENSE, NOTICE       Apache-2.0
```

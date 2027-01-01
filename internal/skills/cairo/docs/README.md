# Cairo v0.21.2 documentation

> Cairo is a PHP application server in one Go binary: HTTP and gRPC servers are declared in PHP, Go does the networking, and every request runs in its own PHP fiber, so a wait suspends only its fiber.

Guides build a service from an empty folder, step by step; the Reference has every feature, its options and its limits. Each page is Markdown.

## Guides

- [Guides](guides.md)

## Guides: Start here

- [Your first app: a JSON API in ten minutes](first-app.md)
- [Which mode does my app need?](choose-a-mode.md)

## Guides: Build services

- [A REST API on PostgreSQL](rest-api.md)
- [A gRPC service and its client](grpc-service.md)
- [Call several services at once](parallel-calls.md)
- [Move CPU work off the request](offload-work.md)
- [Stream an export and push live updates](live-updates.md)
- [A chat room with WebSockets](chat-room.md)
- [Commands and queue workers](workers.md)
- [Go and PHP in one app](go-and-php.md)
- [Rust and PHP in one app](rust-and-php.md)

## Guides: Run your framework

- [A Laravel app on Cairo, through Octane](laravel.md)
- [A Symfony app on Cairo](symfony.md)
- [WordPress and other PHP scripts](wordpress.md)

## Guides: Production

- [Ship it: Docker, HTTPS and limits](production.md)
- [Watch it: metrics, slow requests and traces](observe.md)
- [Keep a C extension from blocking](c-extensions.md)

## Reference

- [Overview](overview.md)

## Reference: Start

- [Install, supported platforms and known limitations](install.md)
- [The cairo CLI: set an app up, run it, upgrade it and build its image](cairo-cli.md)
- [cairo.yml: an app's settings in one file](configuration.md)
- [Docker: the official image](docker.md)
- [Adding PHP extensions: the native image and static builds](extensions.md)
- [Programs: `cairo run`, for a script or a server that a PHP file starts itself](programs.md)
- [How it works](how-it-works.md)
- [Stability: what a release may change](stability.md)
- [Upgrading to 0.21](upgrading.md)

## Reference: API

- [PHP API: every class and function](api.md)
- [Command line: `cairo run`, `serve`, `php`, `gen`, `funcs`, `skills`, `admin` and the environment](command-line.md)

## Reference: Serving

- [HTTP server: timeouts, bodies, uploads and headers](http-server.md)
- [HTTPS and HTTP/2](https.md)
- [gRPC](grpc.md)
- [Middleware](middleware.md)
- [Response cache](response-cache.md)
- [Compression: zstd, Brotli and gzip](compression.md)
- [Streamed answers, Server-Sent Events and files](streaming.md)
- [WebSockets and topics](websockets.md)
- [TLS for outgoing connections](tls.md)

## Reference: Concurrency

- [Concurrency in each mode](modes.md)
- [Blocking, in pictures](blocking-in-pictures.md)
- [Context and deadlines](context.md)
- [Concurrency API](concurrency.md)
- [Request state: Context values](context-values.md)
- [Request-local statics](request-local.md)
- [Runtime hooks](runtime-hooks.md)
- [Extensions and other waits without a hook](nonblocking.md)
- [Which level each extension can take](extension-levels.md)
- [Time slices](time-slices.md)
- [Finding blocking code](blocking.md)
- [Finding races](races.md)
- [Slow request log](slow-requests.md)
- [Heavy routes](heavy-routes.md)

## Reference: Data and I/O

- [MySQL and MariaDB, and a recommended setting](mysql.md)
- [PostgreSQL](postgresql.md)
- [Connection pools](pools.md)
- [Cairo\Net](net.md)

## Reference: Native code

- [Native functions: Go code that PHP calls, and PHP code that Go calls](native-functions.md)
- [Native functions in Rust](native-functions-rust.md)
- [Native routes: HTTP routes that Go or Rust answers](native-routes.md)
- [The wire format between Go and PHP](wire-format.md)

## Reference: Running applications

- [PHP command line: artisan, bin/console and Composer on the Cairo binary](cli.md)
- [Isolated mode](isolated-mode.md)
- [Classic mode: WordPress and other script apps](classic.md)
- [Frameworks: PSR-15, Symfony and Laravel](frameworks.md)
- [Compatibility: the apps and frameworks tested on Cairo](compatibility.md)
- [Reloading the code: `--watch` and the reload signal](reload.md)
- [The admin API: status, reload, drain, stop and logs of a running server](admin-api.md)
- [Thread supervision](supervision.md)
- [Overload: more requests than the server can run](overload.md)
- [Metrics, health probes and tracing](observability.md)
- [Datadog and other tracing extensions](datadog.md)

## Reference: Tooling

- [IDE and static analysis](ide.md)
- [Building Cairo, PHP settings and the static binary](building.md)

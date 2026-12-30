# Cairo documentation

User documentation for [Cairo](https://github.com/cairophp/cairo), a PHP
application server written in Go: you declare HTTP and gRPC servers in PHP,
and Go does the serving. Every request runs in its own PHP Fiber, and a
fiber that waits leaves its thread to the others, so one PHP thread can hold
thousands of requests at once.

New to Cairo? Start with the [Guides](guides.md): hands-on
tutorials that build a service step by step, from your first app to a
gRPC service, a Laravel or Symfony app and a server in production. The
pages below are the reference: every feature, its options and its limits.

These pages describe the `main` branch of Cairo;
[CHANGELOG.md](https://github.com/cairophp/cairo/blob/main/CHANGELOG.md) says
which release has what. Paths such as `examples/greeter` are in the Cairo
repository.

For coding agents, the site has every page as Markdown: the index is
[llms.txt](https://cairophp.github.io/docs/llms.txt) and all pages in one
file [llms-full.txt](https://cairophp.github.io/docs/llms-full.txt). In an
app, `cairo skills publish` writes skills with these pages, of the release
the binary is, where Claude Code, Codex, Copilot, Cursor and Gemini CLI find
them ([`cairo skills publish`](command-line.md#cairo-skills-publish)).

## Start

- [Install, supported platforms and known limitations](install.md)
- [The cairo CLI: set an app up, run it, upgrade it and build its image](cairo-cli.md)
- [cairo.yml: an app's settings in one file](configuration.md)
- [Docker: the official image](docker.md)
- [Adding PHP extensions: the native image and static builds](extensions.md)
- [Programs: `cairo run`, for a script or a server that a PHP file starts itself](programs.md)
- [How it works](how-it-works.md)
- [How Cairo works, animated: a request through the whole process](https://cairophp.github.io/docs/how-cairo-works.html)
- [Stability: what a release may change](stability.md)
- [Upgrading to 0.21](upgrading.md)

## API

- [PHP API: every class and function](api.md)
- [Command line: `cairo run`, `serve`, `php`, `gen`, `funcs`, `skills`, `admin` and the environment](command-line.md)

## Serving

- [HTTP server: timeouts, bodies, uploads and headers](http-server.md)
- [HTTPS and HTTP/2](https.md)
- [gRPC](grpc.md)
- [Middleware](middleware.md)
- [Response cache](response-cache.md)
- [Compression: zstd, Brotli and gzip](compression.md)
- [Streamed answers, Server-Sent Events and files](streaming.md)
- [WebSockets and topics](websockets.md)
- [TLS for outgoing connections](tls.md)

## Concurrency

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

## Data and I/O

- [MySQL and MariaDB, and a recommended setting](mysql.md)
- [PostgreSQL](postgresql.md)
- [Connection pools](pools.md)
- [Cairo\Net](net.md)

## Native code

- [Native functions: Go code that PHP calls, and PHP code that Go calls](native-functions.md) (0.14, as PHP functions from 0.15)
- [Native functions in Rust](native-functions-rust.md) (0.15)
- [Native routes: HTTP routes that Go or Rust answers](native-routes.md)
- [The wire format between Go and PHP](wire-format.md)

## Running applications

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

## Tooling

- [IDE and static analysis](ide.md)
- [Building Cairo, PHP settings and the static binary](building.md)

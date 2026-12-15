# Command line

Everything the `cairo` binary takes, in one place. `cairo` with no
arguments prints the same summary.

## `cairo serve`

```sh
cairo serve server.php [options]     # a declaration: the servers server.php returns
cairo serve public/                  # a folder of scripts, served as PHP-FPM serves it
cairo serve public/index.php         # one front controller, or Symfony's (with cairophp/symfony-runtime)
```

What `cairo serve` does with its argument:

| Argument | Served as |
|---|---|
| A PHP file that returns a `Cairo\App` | the HTTP and gRPC servers it declares, in the [mode](modes.md) it chooses |
| A front controller with Symfony's runtime set to `Cairo\Symfony\Runtime` | the Symfony app, in isolated mode unless its options say fibers ([Frameworks](frameworks.md#symfony-through-its-front-controller)) |
| A folder, or a PHP file that declares no `Cairo\App` | [classic mode](classic.md) with no declaration: each request runs its script, as under PHP-FPM |

| Option | Default | What it does |
|---|---|---|
| `--threads N` | one per CPU the process may use: the machine's, or [a container's CPU limit](docker.md) | PHP request threads. Overrides `$app->threads()` |
| `--offload-threads N` | as `--threads` | PHP threads for `Cairo\offload()` jobs. Overrides `$app->offloadThreads()`. With a number they load the app as the server starts; by default each loads it at its first job |
| `--php-ini FILE` | `$CAIRO_PHP_INI`, then `$PHPRC`, then PHP's own search | A `php.ini` file, or a directory that holds one. Never the current directory |
| `--grace 30s` | 30 s | How long a stop waits for the requests in flight ([Thread supervision](supervision.md)) |
| `--drain 5s` | 0 | After a stop signal, how long to keep serving while `/readyz` answers 503 ([Health probes](observability.md#health-and-readiness-probes)) |
| `--watch` | off | Reload the code when a file changes: new threads, no dropped request ([Reloading the code](reload.md)) |
| `--watch-path PATH` | the server file's directory | What `--watch` looks at instead; repeatable, and implies `--watch` |
| `--listen :8080` | `:8080` | The address, for a folder or a plain script. A declaration names its own addresses |
| `--timeout 30s` | none | A deadline for each request, for a folder or a plain script: past it the script stops and the client gets 504 |
| `--huge-pages=false` | on | Do not ask the kernel for [huge pages](docker.md#huge-pages) for opcache's memory |
| `--compress` | off | [Compress](compression.md) what the scripts answer, for a folder or a plain script. A declaration calls `$http->compress()` |

Signals:

| Signal | What happens |
|---|---|
| `SIGTERM`, `SIGINT` | Stop: the readiness probe answers 503, after `--drain` no new connection is taken, and the requests in flight get `--grace` to end. A second signal ends the wait |
| `SIGUSR1` | Reload the code: each thread is replaced by one that ran `server.php` anew, a quarter of them at a time. Code that fails to load replaces nothing. A changed declaration (new routes, servers or addresses) is refused: restart for it |

Logs go to stderr, one structured line each (`time=... level=INFO msg=...`).

## `cairo php`

PHP's own command line, with the PHP built into the binary: `cairo php`
takes what `php` takes.

```sh
cairo php -v
cairo php -r 'echo PHP_VERSION, "\n";'
cairo php -d memory_limit=512M script.php
cairo php artisan migrate
cairo php bin/console cache:clear
cairo php composer.phar install
```

The binary is also PHP when it is started under the name `php` (a link
named `php`, as the official image has) or with PHP's own arguments.
Scripts run under Cairo's fiber scheduler, so `async()`, `Channel` and the
other concurrency functions work in them. [PHP command line](cli.md) has
the details: signals, the `php.ini` it reads, and programs with an event
loop of their own.

## `cairo gen`

```sh
cairo gen [--out gen] [-I DIR]... file.proto...
```

Writes PHP classes for the messages, an interface for each service, and a
client for each, from `.proto` files ([gRPC](grpc.md)).

| Option | Default | What it does |
|---|---|---|
| `--out DIR` | `gen` | Where the files go; an `autoload.php` there loads them |
| `-I DIR` | none | More directories to look for the files a `.proto` imports, after its own directory; repeatable |

## `cairo funcs`

New in 0.14. Lists the
[native functions](native-functions.md) compiled into the binary,
one a line: the name, `quick` (it runs on the calling PHP thread) or `waits`
(it runs in Go while the fiber is suspended), the Go types of its
argument and result and, from 0.15, the PHP function it is.

```
$ cairo funcs
geo.distance  quick  geo.Points -> float64  Native\Geo\distance($from, $to)
geo.geocode   waits  geo.Query -> geo.Place  Native\Geo\geocode($q)
```

| Flag | Default | What it does |
|---|---|---|
| `--stubs DIR` | none | New in 0.15. Writes the PHP functions as stubs for editors and static analysis instead of listing them: a file for each namespace (`DIR/Native/Geo/functions.php`), and prints the files it wrote ([Editors and static analysis](native-functions.md#editors-and-static-analysis)) |

## `cairo skills publish`

New in 0.15.2. Writes skills for coding agents
(Claude Code, Codex, Copilot, Cursor, Gemini CLI and others) into the app in
the working directory, so an agent that works on the app knows how to build
on Cairo: the modes, HTTP and gRPC, the concurrency API, non-blocking
extensions, native functions, deployment and the usual pitfalls, with the
best practice for each. The skills are in the binary and name its version,
so they describe the release that serves the app.

```
$ cairo skills publish --laravel
.agents/skills/cairo
.agents/skills/cairo-laravel
.claude/skills/cairo
.claude/skills/cairo-laravel
```

| Flag | Default | What it does |
|---|---|---|
| `--laravel` | off | Adds `cairo-laravel`: the runtime ([cairophp/laravel](https://github.com/cairophp/laravel)) and the Octane driver |
| `--symfony` | off | Adds `cairo-symfony`: the Symfony runtime ([cairophp/symfony-runtime](https://github.com/cairophp/symfony-runtime)) |
| `--dir DIR` | `.agents/skills` and `.claude/skills` | Writes into this directory instead; repeat it for several |

Each skill is a folder with a `SKILL.md`. The files of a skill are replaced
each time, and any other file is left alone. Commit them with the app, and
publish again after the app moves to another Cairo release.

## `cairo version`

Prints the version: `cairo v0.17.0`. From 0.14, a binary that the
[builder](native-functions.md#building-a-binary-with-your-functions) made
also lists the Go modules that were added to it, each with its version and
checksum.

## Environment variables

| Variable | Read by | What it does |
|---|---|---|
| `CAIRO_PHP_INI` | `serve`, `php` | The `php.ini` file or directory, as `--php-ini` |
| `CAIRO_HUGE_PAGES=off` | `serve` | As `--huge-pages=false` |
| `PHPRC` | `serve`, `php` | PHP's own: where to look for `php.ini` when neither of the above is set |
| `CAIRO_SCHEDULER=off` | `php` | Run the script with no fiber scheduler, for a program with an event loop of its own ([PHP command line](cli.md#programs-with-their-own-event-loop)) |
| `CAIRO_PHP_CLI` | `php` | Hand every `cairo php` command to another PHP binary ([PHP command line](cli.md)) |
| `GOMAXPROCS` | `serve` | Unset, Cairo gives Go one processor per CPU the process may use (a container's CPU limit counts) plus one per PHP thread, so a PHP thread never waits for Go. Set, it is used as it is, and the default number of PHP threads is one per CPU of the machine |
| `GOGC` | `serve` | Unset, Cairo sets Go's collector to 400: Go's heap is small, since request data lives in PHP. Set, it is used as it is |
| `OTEL_*` | `serve` | The OpenTelemetry settings of `$app->tracing()` ([Tracing](observability.md#tracing)) |

Secrets your app needs (database passwords, API keys) are read by your
own PHP with `getenv()`, as under any PHP server.

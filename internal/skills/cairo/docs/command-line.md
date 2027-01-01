# Command line

Everything the Cairo runtime takes, in one place. `cairo` with no
arguments prints the same summary.

The command you type in an app is usually the [cairo CLI](cairo-cli.md),
which installs the runtime that the app pins as `cairo-runtime` and hands
`run`, `serve`, `php` and `funcs` to it with the app's
[cairo.yml](configuration.md): their options are the ones below. The runtime
installed on its own (`install.sh` of cairophp/cairo, the image) still
answers to `cairo`.

## `cairo run`

```sh
cairo run [options] server.php           # a program that starts its servers
cairo run [options] import.php --all     # a script; --all is the script's own
cairo run [options] public/              # a folder: a site, as under PHP-FPM
cairo run                                # cairo.yml's app.entry, or else server.php
cairo run -r 'echo PHP_VERSION, "\n";'   # PHP's own options, below
```

One command for everything. What it does with its argument:

| Argument | What happens |
|---|---|
| A PHP file | It runs once, from top to bottom, as a [program](programs.md): a script, or servers that it starts itself. The process ends with the program's exit status |
| A folder | It is served as a site in [classic mode](classic.md#serving-a-folder): each request runs its script, as under nginx and PHP-FPM |
| The front controller of a Symfony app with `cairophp/symfony-runtime` | The app is served ([Frameworks](frameworks.md#symfony-through-its-front-controller)) |
| A file that returns a `Cairo\App` | The servers it declares are served, as in the releases before 0.21 ([Upgrading](upgrading.md)) |
| `-` | The script that standard input has |

Options stand before the file. What follows the file is the program's own
`$argv`.

PHP's own options work as they do for `php`: `-d name=value` for a setting,
`-r CODE`, `-l FILE`, `-v`, `-m`, `-i`, `--ini` and `--ri NAME` ([PHP command
line](cli.md#options)).

The others are for the servers:

| Option | Default | What it does |
|---|---|---|
| `--mode M` | `fiber` | How the servers answer requests: `fiber`, `isolated` or `classic` ([Choosing the mode](programs.md#choosing-the-mode)). Wins over `app.mode` of cairo.yml; a mode that the code sets with `Config::concurrency()` must be the same |
| `--threads N` | one per CPU the process may use: the machine's, or [a container's CPU limit](docker.md) | PHP threads that answer requests. Overrides `Config::threads()`. With `1` the requests of a program run on its own thread and share its variables ([One thread](programs.md#one-thread)) |
| `--offload-threads N` | as `--threads` | PHP threads for `Cairo\offload()` jobs. Overrides `Config::offloadThreads()`. With a number they load the app as the servers start; by default each loads it at its first job |
| `--config FILE` | `$CAIRO_CONFIG`, then `cairo.yml` in the current directory | The [cairo.yml](configuration.md) to go by. The runtime looks no further up; the CLI finds the app's file and names it |
| `--php-ini FILE` | `$CAIRO_PHP_INI`; with a cairo.yml, its `php_ini` or none; else `$PHPRC`, then PHP's own search | A `php.ini` file, or a directory that holds one. Never the current directory ([php.ini](configuration.md#phpini)) |
| `--grace 30s` | cairo.yml's `limits.grace`, else 30 s | How long a stop waits for the requests in flight ([Thread supervision](supervision.md)) |
| `--drain 5s` | cairo.yml's `limits.drain`, else 0 | After a stop signal, how long to keep serving while `/readyz` answers 503 ([Health probes](observability.md#health-and-readiness-probes)) |
| `--admin-socket auto` | cairo.yml's `admin.socket`, `auto`; `off` without a cairo.yml | Where the [admin API](admin-api.md) listens: `auto` (a place known from the app's directory), a path, or `off` for none (`no`, `false` and `0` too, in any case) |
| `--watch` | off | Start again with the new code when a file changes ([Reloading the code](reload.md)) |
| `--watch-path PATH` | the file's directory | What `--watch` looks at instead; repeatable, and implies `--watch` |
| `--listen :8080` | `:8080` | The address for a folder, or for the first HTTP server of cairo.yml. A program names its own addresses |
| `--timeout 30s` | none | A deadline for each request of a folder: past it the script stops and the client gets 504. A program has `Middleware::timeout()` |
| `--time-slice 5ms` | 5 ms | For how long a request computes before the thread's other requests get their turn; `0` for until it waits ([Time slices](time-slices.md)). Overrides `Config::timeSlice()` |
| `--race` | off | Watch the static properties and the shared objects that requests race for, for development and tests ([Finding races](races.md)). Exit status 66 when it found one. Overrides `Config::detectRaces()` |
| `--huge-pages=false` | on | Run Cairo's code and opcache's memory on pages of 4 KiB, not [huge pages](docker.md#huge-pages) |
| `--sched-batch=false` | on | Leave the server's threads under the normal scheduling policy, not Linux's [batch policy](docker.md#the-batch-policy) |
| `--compress` | off | [Compress](compression.md) what the scripts of a folder answer. A program calls `$http->compress()` |

Signals:

| Signal | What happens |
|---|---|
| `SIGTERM`, `SIGINT` | The servers stop: the readiness probe answers 503, after `--drain` no new connection is taken, and the requests in flight get `--grace` to end. Then `serve()` returns and the program goes on to its end. A second signal ends the wait. A program can [take the signal itself](programs.md#stop-it-yourself) |
| `SIGUSR1` | New code: a program is started anew in place, and a folder gets new threads with no request refused ([Reloading the code](reload.md)) |

Logs go to stderr, one structured line each (`time=... level=INFO msg=...`).

An option comes first, then the environment, then cairo.yml. What the file and
the program both set is an error ([cairo.yml](configuration.md)).

## `cairo serve`

The command that served an app before `cairo run`, which does all that it
does. It takes the same options, on either side of its argument. New apps
use `cairo run`; what `cairo serve` ran before, it still runs:

| Argument | Served as |
|---|---|
| A PHP file that returns a `Cairo\App` | The servers it declares |
| A PHP file that makes its servers itself | As `cairo run` runs it |
| A folder, or a PHP file that does neither | A site in [classic mode](classic.md#serving-a-folder): each request runs its script, and a file is the front controller |
| Nothing | cairo.yml's `app.entry`, or else `server.php` |

So one thing differs between the two: a plain PHP file, such as
`public/index.php`. `cairo serve` runs it for each request, and `cairo run`
runs it once, as `php` does. Give `cairo run` the folder.

## `cairo php`

PHP's own command line, with the PHP built into the binary: it takes what
`php` takes, and starts no server.

```sh
cairo php -v
cairo php artisan migrate
```

`cairo run` runs the same scripts, with opcache and its JIT on. The binary is
also PHP when it is started under the name `php` (a link named `php`, as the
official image has) or with PHP's own arguments. [PHP command line](cli.md)
has the details: signals, the `php.ini` it reads, and programs with an event
loop of their own.

## `cairo gen`

```sh
cairo gen [--out gen] [-I DIR]... file.proto...
```

Writes PHP classes for the messages, and for each service an interface, a
client and the compiled `.proto` file, from `.proto` files ([gRPC](grpc.md)).
It writes nothing when two of the classes would be one to PHP, whose class
names have no case (from 0.21).

| Option | Default | What it does |
|---|---|---|
| `--out DIR` | `gen` | Where the files go; an `autoload.php` there loads them |
| `-I DIR` | none | More directories to look for the files a `.proto` imports, after its own directory; repeatable |

The [cairo CLI](cairo-cli.md) has the same command, which needs no runtime.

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
publish again after the app moves to another Cairo release. The
[cairo CLI](cairo-cli.md#skills-for-coding-agents) has the same command,
which writes the skills of the app's release and publishes them again on
`cairo upgrade`.

## `cairo admin`

New in 0.18. Asks the server of the app in the current directory, through
its [admin API](admin-api.md):

```sh
cairo admin info | stats | config    # what it runs, its threads, its settings (JSON)
cairo admin reload | drain | stop
cairo admin logs [-f]
```

| Flag | Default | What it does |
|---|---|---|
| `--socket PATH` | the socket of the cairo.yml in the current directory | The admin socket of another server |
| `-f` | off | With `logs`: go on with the new lines |

## `cairo version`

Prints the version: `cairo v0.21.2`. From 0.14, a binary that the
[builder](native-functions.md#building-a-binary-with-your-functions) made also
lists the Go modules that were added to it, each with its version and
checksum. A binary whose PHP was compiled with a profile, as a release's is,
names it on the line after the version, `PHP profile:` ([one static
binary](building.md#one-static-binary)).

## Environment variables

| Variable | Read by | What it does |
|---|---|---|
| `CAIRO_CONFIG` | `run`, `serve`, `php`, `admin` | The cairo.yml, as `--config` ([cairo.yml](configuration.md)) |
| `CAIRO_PHP_INI` | `run`, `serve`, `php` | The `php.ini` file or directory, as `--php-ini` |
| `CAIRO_HUGE_PAGES=off` | `run`, `serve` | As `--huge-pages=false`; from 0.19, `0`, `false` and `no` as well, in any case |
| `CAIRO_SCHED_BATCH=off` | `run`, `serve` | As `--sched-batch=false`; `0`, `false` and `no` as well, in any case |
| `CAIRO_TIME_SLICE` | `run`, `serve` | As `--time-slice`: `10ms`, or `0` for none |
| `CAIRO_RACE=on` | `run`, `serve` | As `--race`; `0`, `false`, `no` and `off` for off |
| `PHPRC` | `run`, `serve`, `php` | PHP's own: where to look for `php.ini` when neither of the above is set and there is no cairo.yml |
| `CAIRO_SCHEDULER=off` | `run`, `php` | Run the script with no fiber scheduler, for a program with an event loop of its own ([PHP command line](cli.md#programs-with-their-own-event-loop)) |
| `CAIRO_PHP_CLI` | `php` | Hand every command of `cairo php` and the name `php` to another PHP binary ([PHP command line](cli.md)) |
| `GOMAXPROCS` | `run`, `serve` | Unset, Cairo gives Go one processor per CPU the process may use (a container's CPU limit counts) plus one per PHP thread, so a PHP thread never waits for Go. Set, it is used as it is, and the default number of PHP threads is one per CPU of the machine |
| `GOGC` | `run`, `serve` | Unset, Cairo sets Go's collector to 400: Go's heap is small, since request data lives in PHP. Set, it is used as it is |
| `OTEL_*` | `run`, `serve` | The OpenTelemetry settings of `Config::tracing()` ([Tracing](observability.md#tracing)) |

Secrets your app needs (database passwords, API keys) are read by your
own PHP with `getenv()`, as under any PHP server.

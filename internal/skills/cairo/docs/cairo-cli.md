# The cairo CLI

New with Cairo 0.18. `cairo` is the command you type for a Cairo app, on
Linux, macOS and Windows: it sets an app up, installs the Cairo runtime that
the app pins and runs it, talks to the server that runs, builds the app's own
runtime and image, and writes what the app needs from Cairo (gRPC code, IDE
stubs, the skills of coding agents). It lives in its own repository,
[cairophp/cli](https://github.com/cairophp/cli), with releases of its own.

```sh
curl -fsSL https://raw.githubusercontent.com/cairophp/cli/main/install.sh | sh
cd my-app
cairo init            # cairo.yml, a production php.ini, cairo.lock, the runtime
cairo serve --watch   # http://127.0.0.1:8000
```

The script installs into `~/.local/bin` (`CAIRO_BIN` names another
directory, `CAIRO_CLI_VERSION` a release) and checks the binary against the
release's `SHA256SUMS` first. On Windows, download `cairo-windows-amd64.exe`
from the [releases](https://github.com/cairophp/cli/releases) and rename it
`cairo.exe`. With Go: `go install github.com/cairophp/cli/cmd/cairo@latest`.

## The runtime and the CLI

Cairo is two programs:

| | The runtime | The CLI |
|---|---|---|
| What it is | The server, with PHP inside ([Install](install.md)) | The command you type |
| Repository | cairophp/cairo | cairophp/cli |
| Runs on | Linux, amd64 and arm64; the image `ghcr.io/cairophp/cairo` elsewhere | Linux, macOS and Windows, amd64 and arm64 |
| Versions | One binary for each release and PHP version | Its own releases, which work with every runtime from 0.18 |
| Installed as | `cairo-runtime`, by the CLI, in `~/.cairo` | `cairo` |

The CLI finds the app, installs the runtime that the app pins and hands the
command to it:

- **On Linux** the runtime runs on the machine. `cairo serve` becomes
  `cairo-runtime serve` with the same process id, so a signal or a service
  manager reaches the runtime as it would reach it started by hand.
- **On macOS and Windows** the runtime runs in Docker. The app's directory is
  the container's `/app`, the ports of `cairo.yml`'s servers are published,
  a server on the loopback address is published on the machine's loopback
  address, and the variables that `cairo.yml` names (`${NAME}`) are passed
  in. `CAIRO_RUNTIME=docker` runs it so on Linux too.

The runtime is the same binary as before: everything on these pages that
says `cairo serve` or `cairo php` works with the CLI in front of it, and the
runtime installed on its own (`install.sh` of cairophp/cairo, the image)
still answers to `cairo` there. The CLI installs it as `cairo-runtime`, and
the images have that name too, so the two never take each other's place on
one machine. When another `cairo` comes first on the `PATH` (a runtime
installed before), the CLI's install script says so.

Outside an app (no `cairo.yml` here or above), `cairo serve`, `php` and
`funcs` run on the newest runtime the CLI has installed, on Linux: so
`php artisan cairo:serve` and Octane, which start `cairo serve` themselves,
work in an app that has no `cairo.yml` yet.

## The app: cairo.yml and cairo.lock

[cairo.yml](configuration.md), in the app's root, says which Cairo and PHP
the app runs on, the php.ini it uses, its PHP threads, its limits and its
servers. The runtime and the CLI read it with the same code. A command
finds the app as git finds a repository: the `cairo.yml` in the current
directory or above it.

`cairo.lock`, next to it, is the exact release (`v0.18.1`) and the SHA-256 of
each file of it that the CLI downloads, so every machine of the app runs the
same bytes:

```json
{
  "cairo": "v0.18.1",
  "php": "8.4",
  "assets": {
    "linux-amd64": {"name": "cairo-php8.4-linux-amd64", "sha256": "..."},
    "linux-arm64": {"name": "cairo-php8.4-linux-arm64", "sha256": "..."}
  },
  "image": "ghcr.io/cairophp/cairo:0.18.1-php8.4"
}
```

Commit both files. A command writes the lock when it is missing, or when
`cairo.yml` asks for another release or PHP than the lock has
(`cairo: "0.19"` with a lock of 0.18.1). Every download is checked against
the release's `SHA256SUMS`, and the runtime of the lock against the lock by
`cairo install` and `cairo doctor`. The runtimes are kept in `$CAIRO_HOME`
(`~/.cairo` by default): `runtimes/v0.18.1/php8.4/cairo-runtime`.

## Commands

| Command | What it does |
|---|---|
| `cairo init` | Sets the app in the current directory up ([below](#cairo-init)) |
| `cairo install` | Installs the runtime of `cairo.lock`, writing the lock from `cairo.yml` first where it is missing or out of date. In Docker, pulls the image |
| `cairo serve`, `cairo php`, `cairo funcs` | The runtime's commands ([Command line](command-line.md)), on the app's runtime and with its `cairo.yml`. Their flags are the runtime's: `cairo serve --watch`, `cairo php artisan migrate` |
| `cairo status` | What the running server serves, its PHP threads and the requests in flight |
| `cairo reload` | New code without a restart ([Reloading the code](reload.md)) |
| `cairo drain` | The readiness probe answers 503, and the server goes on serving |
| `cairo stop` | Stops the server, with the drain of `cairo.yml` |
| `cairo logs [-f]` | The server's last 1,000 log lines, and with `-f` the new ones |
| `cairo upgrade [VERSION]` | Moves the app to the newest Cairo, or to `VERSION` ([below](#upgrading)) |
| `cairo upgrade --cli` | Replaces the CLI with its newest release ([below](#upgrading)) |
| `cairo ext add`, `remove`, `list` | The PHP extensions of the app's own runtime ([below](#extensions-and-native-functions)) |
| `cairo build` | Builds the app's own runtime from `build:` ([below](#extensions-and-native-functions)) |
| `cairo docker` | Writes the app's `Dockerfile` and `.dockerignore` ([below](#an-image-for-the-app)) |
| `cairo gen` | PHP classes, service interfaces and clients for `.proto` files ([gRPC](grpc.md)), as the runtime's `cairo gen`; needs no runtime |
| `cairo stubs` | Requires `cairophp/stubs` of the app's Cairo as a dev package ([IDE and static analysis](ide.md)) |
| `cairo skills publish` | The skills of the app's Cairo release for coding agents ([below](#skills-for-coding-agents)) |
| `cairo doctor` | What the app runs on, and what is missing or out of date |
| `cairo version` | The CLI's version, and the Cairo of the app here |

`status`, `reload`, `drain`, `stop` and `logs` use the runtime's
[admin API](admin-api.md): on Linux the socket of the app's directory, and in
Docker `cairo admin` inside the app's container. They find the server that
runs from the app's directory, wherever in the app you are.

## `cairo init`

```sh
cairo init                       # asks which framework, on a terminal
cairo init --laravel             # a Laravel app on the Cairo runtime
cairo init --laravel --octane    # a Laravel app through Laravel Octane
cairo init --symfony             # a Symfony app through its front controller
cairo init --php 8.4 --cairo 0.18
```

`init` writes `cairo.yml` and a `php.ini` with production settings, writes
the lock of the newest release (or of `--cairo`) and installs its runtime.
For an app with no framework it writes a `server.php` that answers
`Hello from Cairo`. It never guesses the framework: with no flag it asks on
a terminal, and elsewhere (a script, CI) it sets up an app with no
framework unless a flag names one. A flag that
names a framework the directory does not look like (no `artisan`, no
`public/index.php`) is refused.

| Flag | What it does |
|---|---|
| `--laravel` | Requires [cairophp/laravel](https://github.com/cairophp/laravel) and publishes its `server.php` ([Laravel](laravel.md)) |
| `--octane` | With `--laravel`: also Laravel Octane and its Cairo driver ([cairophp/laravel-octane](https://github.com/cairophp/octane)), served with `cairo php artisan octane:start --server=cairo` |
| `--symfony` | Requires [cairophp/symfony-runtime](https://github.com/cairophp/symfony-runtime) and names it in `composer.json` ([Symfony](frameworks.md#symfony-through-its-front-controller)) |
| `--php 8.4` | The PHP version; the newest of the release by default |
| `--cairo 0.18` | The Cairo version, `0.18` or `0.18.1`; the newest by default |
| `--force` | Writes `cairo.yml` and `php.ini` again where they are |
| `--no-composer` | Prints the Composer commands instead of running them |

The `cairo.yml` it writes serves on `127.0.0.1:8000` unless `CAIRO_LISTEN`
says otherwise (`${CAIRO_LISTEN:-127.0.0.1:8000}`), so the same file serves
on the machine and on `:8080` in the image. Its `php.ini` turns opcache's
check of the files off (`opcache.validate_timestamps = 0`: a reload still
loads new code, [Reloading the code](reload.md)), hides PHP's version, turns
assertions off, logs errors instead of showing them and leaves the JIT
commented out. Read both files and change what your app needs: they are
yours from then on. `.cairo/` is added to `.gitignore`: it is the app's own
runtime, which `cairo build` makes on each machine.

## Upgrading

```sh
cairo upgrade             # the app, to the newest Cairo
cairo upgrade 0.19.1      # the app, to that release
cairo upgrade --cli       # the CLI itself, to its newest release
```

`cairo upgrade` moves the app to another Cairo: `cairo.yml` (as precise as it
was: `0.19` or `0.19.1`), `cairo.lock` and the runtime. The PHP version
stays: the one `cairo.yml` names, or else the one the app ran on, and the
release must have it. Then it publishes
again the skills that the app published (the same folders, with the
framework skills it had), requires the stubs of the new release where the
app requires them, and says when the app's own runtime must be built again
(`cairo build`). With no version it refuses to move the app to an older
release or to the one it has.

Read the [CHANGELOG](https://github.com/cairophp/cairo/blob/main/CHANGELOG.md)
and [Upgrading](upgrading.md) before you move to another minor version.

`cairo upgrade --cli` replaces the CLI with its newest release, checked
against the release's `SHA256SUMS`, and changes nothing of the app. On
Windows the old file is kept beside it as `cairo.exe.old` until the next
command removes it. A CLI installed with `go install` is upgraded the same
way, or with `go install` again.

## Extensions and native functions

The release's runtime has the extensions that
[Install](install.md) lists. An app that needs more, or that brings
[native functions](native-functions.md) in Go or Rust, has a runtime of its
own, which `build:` in `cairo.yml` describes and `cairo build` makes:

```sh
cairo ext add ldap soap                    # PHP's own extensions
cairo ext add --pecl imagick redis-6.1.0   # from PECL, the newest or a version
cairo ext list                     # the runtime's, and the app's
cairo build
```

```yaml
build:
  extensions: [ldap, soap]
  pecl: [imagick, redis-6.1.0]
```

An extension the runtime has already is not added, and a name that is not
one of PHP's own extensions needs `--pecl`; the system libraries an
extension needs are installed with it. With extensions, the
app's runtime is an image: the release's
[native image](extensions.md#the-native-image) (Debian, `-trixie`) with the
extensions installed, built as `cairo-app-<hash>`. With native functions,
it is a binary: the [builder](native-functions.md#building-a-binary-with-your-functions)
builds the release's binary with the app's Go modules (`build.go`, a module
path with its version, or a directory of the app) or its Rust package
(`build.rust`) into `.cairo/bin/cairo-runtime`. One app has one or the
other: a static binary cannot load extensions, so both at once are refused.

`cairo build` runs in Docker on every system. From then on `cairo serve`,
`php` and `funcs` run the app's runtime, and refuse to run when `build:`,
the release or the PHP changed since it was built: `cairo build` again.

## An image for the app

```sh
cairo docker
docker build -t my-app .
docker run -p 8080:8080 my-app
```

`cairo docker` writes a `Dockerfile` for the app's release: Composer's
packages installed with `--no-dev` in a stage of their own, the app's own
runtime where `build:` has one, and `CAIRO_LISTEN=:8080`. It writes a
`.dockerignore` too, and leaves both alone where they exist (`--force`
writes them again). [Docker](docker.md) says more about the image.

## Skills for coding agents

```sh
cairo skills publish --laravel
```

Writes the skills of the app's Cairo release into `.agents/skills` (Codex,
Copilot, Cursor, Gemini CLI and others) and `.claude/skills` (Claude Code):
how to build on Cairo, and with `--laravel` or `--symfony` how to build on
the framework's package. `--dir DIR` writes into another directory instead,
and can be repeated. The skills come with the release (`cairo-skills.tar.gz`,
checked against its `SHA256SUMS`), so they describe the runtime the app runs
on, and `cairo upgrade` publishes them again. Commit them with the app.

## Environment variables

| Variable | What it does |
|---|---|
| `CAIRO_HOME` | Where the runtimes and the skills are kept (`~/.cairo` by default) |
| `CAIRO_RUNTIME=docker` | Runs the runtime in Docker on Linux too |
| `GITHUB_TOKEN` | Sent to GitHub's API alone, for its rate limit; never with a download |
| `CAIRO_GITHUB_API`, `CAIRO_GITHUB_URL` | A mirror of GitHub's API and of its downloads |

The runtime's own variables ([Command line](command-line.md#environment-variables))
reach it as they are. The CLI sets `CAIRO_CONFIG` to the app's `cairo.yml`,
and `CAIRO_BINARY` to the runtime where it is not set, which the Laravel
and Octane packages read to start the runtime themselves.

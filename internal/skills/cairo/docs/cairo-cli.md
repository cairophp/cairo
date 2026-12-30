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
cairo run --watch     # http://127.0.0.1:8000
```

The script installs into `~/.local/bin` (`CAIRO_BIN` names another
directory, `CAIRO_CLI_VERSION` a release) and checks the binary against the
release's `SHA256SUMS` first, and against its attestation where `gh` is
installed and signed in ([attestations](#attestations)). On Windows, download `cairo-windows-amd64.exe`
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

- **On Linux** the runtime runs on the machine. `cairo run` becomes
  `cairo-runtime run` with the same process id, so a signal or a service
  manager reaches the runtime as it would reach it started by hand.
- **On macOS and Windows** the runtime runs in Docker. The app's directory is
  the container's `/app`, the ports of `cairo.yml`'s servers are published,
  a server on the loopback address is published on the machine's loopback
  address, and the variables that `cairo.yml` names (`${NAME}`) are passed
  in. `CAIRO_RUNTIME=docker` runs it so on Linux too.

The runtime is a binary of its own: everything on these pages that says
`cairo run` works with the CLI in front of it, and the runtime installed on
its own (`install.sh` of cairophp/cairo, the image) still answers to `cairo`
there. The CLI installs it as `cairo-runtime`, and the images have that name
too, so the two never take each other's place on one machine. When another
`cairo` comes first on the `PATH` (a runtime installed before), the CLI's
install script says so.

Outside an app (no `cairo.yml` here or above), `cairo run`, `serve`, `php`
and `funcs` run on the newest runtime the CLI has installed, on Linux: so
`php artisan cairo:serve` and Octane, which start `cairo serve` themselves,
work in an app that has no `cairo.yml` yet.

## The app: cairo.yml and cairo.lock

[cairo.yml](configuration.md), in the app's root, says which Cairo and PHP
the app runs on, the php.ini it uses, its PHP threads, its limits and its
servers. The runtime and the CLI read it with the same code. A command
finds the app as git finds a repository: the `cairo.yml` in the current
directory or above it, through directories that are yours, or root's that
only root may write. As git refuses a repository of another user's, the
CLI stops at a directory of another user's, or one that others may write
and that is not yours (`/tmp`, a shared `/srv`), and refuses a `cairo.yml`
or `cairo.lock` that belongs to one, or that is a link another user made:
there, another user's file would choose the runtime that runs as you. It
goes up the directories as they are, not as links name them, and reads a
`cairo.yml` or `cairo.lock` only when it is a file (not a FIFO or a
device). Where it stops at a `cairo.yml` in a folder of root's that others
may write, it says so. `CAIRO_CONFIG=path/cairo.yml` names the file instead,
as it does for the runtime: the CLI reads that file, under the same checks,
and the `cairo.lock` beside it, and looks for no other. A command that the
runtime starts has it set to the app's file already.

On Windows, files have no Unix owner, and the CLI checks none there: only
that a `cairo.yml` or `cairo.lock` is a file.

`cairo.lock`, next to it, is the exact release (`v0.21.1`) and the SHA-256 of
each file of it that the CLI downloads, so every machine of the app runs the
same bytes:

```json
{
  "cairo": "v0.21.1",
  "php": "8.4",
  "assets": {
    "linux-amd64": {"name": "cairo-php8.4-linux-amd64", "sha256": "..."},
    "linux-arm64": {"name": "cairo-php8.4-linux-arm64", "sha256": "..."}
  },
  "image": "ghcr.io/cairophp/cairo:0.21.1-php8.4@sha256:..."
}
```

The image is locked by its digest too, read from the registry when the
lock is written, so Docker mode and the Dockerfile that `cairo docker`
writes run the same image on every machine. Where the registry cannot be
read, no lock is written: run the command again where it answers. Cairo
0.18.0's images are taken by the digests they were published with, which
the CLI carries, also where a lock names them by their tag alone. The CLI
runs Cairo 0.18.0 and later: an older release cannot read `cairo.yml`. A lock is read only as the CLI writes it:
a field that names another file, path or image is refused.

Commit both files. A command writes the lock when it is missing, or when
`cairo.yml` asks for another release or PHP than the lock has (`cairo: "0.22"`
with a lock of 0.21.1). Every download is checked against the release's
`SHA256SUMS` and its [attestation](#attestations), and the runtime of the lock
against the lock before it runs. The runtimes are kept in `$CAIRO_HOME`
(`~/.cairo` by default): `runtimes/v0.21.1/php8.4/cairo-runtime`.

### Attestations

A release's files have GitHub's build provenance: signed through Sigstore,
it says which workflow built a file, from which commit. The CLI checks it
for every runtime it installs, the skills archive and itself on
`cairo upgrade --cli`: the file must be vouched for by the repository's
`release.yml`, run by the push of the release's tag, at the
commit that the release's tag names. In Docker it checks the lock's image by its digest, built by
`image.yml` at the release's tag, and `cairo build` checks the image it starts from. The
attestation is the release's `attestation.sigstore.json`, or GitHub's
attestations API.

- A file that an attestation does not vouch for is refused, and so is an
  attestation that names another file or image.
- A release from before attestations (Cairo 0.18.0, the CLI 0.1.0 and
  0.1.1) has none: its files are taken only with the `SHA256SUMS` it was
  published with, and Cairo 0.18.0's images only by the digests they were
  published with, whatever the setting below says. The CLI carries both.
- An image is checked the first time the machine runs it, and remembered
  once it was vouched for. A file taken without its attestation is checked
  again at its next use.
- Every later release has one. A later release that shows none, or whose
  check could not be made (GitHub or Sigstore out of reach), is refused: an
  attestation that is missing was taken away. So the first use of such a
  release, or of its image, on a machine needs the network once.
- `CAIRO_REQUIRE_ATTESTATION=0` installs what could not be checked with a
  warning, for a network that cannot reach Sigstore, and `=1` refuses the
  older releases too. An attestation that does not vouch is refused
  whatever the setting.

Sigstore's roots are kept in `$CAIRO_HOME/sigstore`.

`cairo status`, `stop` and `logs` speak only to a socket of yours in a
directory that you alone may use, and `cairo logs` writes control
characters as text on a terminal. `cairo build` sends Docker the pins of
`cairo.lock` and the folders that `build:` names, and nothing else of the
app: the build scripts of the app's crates and modules, and the `configure`
of its extensions, run there with no network
([below](#extensions-and-native-functions)).

## Commands

| Command | What it does |
|---|---|
| `cairo init` | Sets the app in the current directory up ([below](#cairo-init)) |
| `cairo install` | Installs the runtime of `cairo.lock`, writing the lock from `cairo.yml` first where it is missing or out of date. In Docker, pulls the image |
| `cairo run` | Runs the app, a script or a folder ([Command line](command-line.md#cairo-run)) on the app's runtime and with its `cairo.yml`: `cairo run --watch`, `cairo run artisan migrate`. Needs Cairo 0.21; with an older one in `cairo.lock` it says so, and names the two commands below |
| `cairo serve`, `cairo php`, `cairo funcs` | The runtime's other commands ([Command line](command-line.md)), run the same way. `serve` and `php` are what `cairo run` replaces, and every Cairo has them |
| `cairo status` | What the running server serves, its PHP threads and the requests in flight |
| `cairo reload` | New code without a restart ([Reloading the code](reload.md)) |
| `cairo drain` | The readiness probe answers 503, and the server goes on serving |
| `cairo stop` | Stops the server, with the drain of `cairo.yml` |
| `cairo logs [-f]` | The server's last 1,000 log lines, and with `-f` the new ones |
| `cairo upgrade [VERSION]` | Moves the app to the newest Cairo, or to `VERSION` ([below](#upgrading)) |
| `cairo upgrade --cli` | Replaces the CLI with its newest release ([below](#upgrading)) |
| `cairo ext add`, `update`, `remove`, `list`, `check` | The PHP extensions of the app's own runtime, pinned in `cairo.lock` ([below](#extensions-and-native-functions)) |
| `cairo build` | Builds the app's own runtime from `build:`: Cairo's static binary, or with `--debian` the Debian image ([below](#extensions-and-native-functions)) |
| `cairo docker` | Writes the app's `Dockerfile` and `.dockerignore`, with `--scratch` an image of the binary alone ([below](#an-image-for-the-app)) |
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
cairo init --php 8.4 --cairo 0.21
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
| `--octane` | With `--laravel`: also Laravel Octane and its Cairo driver ([cairophp/laravel-octane](https://github.com/cairophp/octane)), served with `cairo run artisan octane:start --server=cairo` |
| `--symfony` | Requires [cairophp/symfony-runtime](https://github.com/cairophp/symfony-runtime) and names it in `composer.json` ([Symfony](frameworks.md#symfony-through-its-front-controller)) |
| `--php 8.4` | The PHP version; the newest of the release by default |
| `--cairo 0.21` | The Cairo version, `0.21` or `0.21.1`; the newest by default |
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
cairo upgrade 0.21.1      # the app, to that release
cairo upgrade --cli       # the CLI itself, to its newest release
```

`cairo upgrade` moves the app to another Cairo: `cairo.yml` (as precise as it
was: `0.21` or `0.21.1`), `cairo.lock` and the runtime. The PHP version stays:
the one `cairo.yml` names, or else the one the app ran on, and the release
must have it. Then it publishes again the skills that the app published (the
same folders, with the framework skills it had), requires the stubs of the new
release where the app requires them, and says when the app's own runtime must
be built again (`cairo build`). With no version it refuses to move the app to
an older release or to the one it has.

Read the [CHANGELOG](https://github.com/cairophp/cairo/blob/main/CHANGELOG.md)
and [Upgrading](upgrading.md) before you move to another minor version.

`cairo upgrade --cli` replaces the CLI with its newest release, checked
against the release's `SHA256SUMS` and its attestation, and changes nothing
of the app. On
Windows the old file is kept beside it as `cairo.exe.old` until the next
command removes it. A CLI installed with `go install` is upgraded the same
way, or with `go install` again.

## Extensions and native functions

The release's runtime has the extensions that
[Install](install.md) lists. An app that needs more, or that brings
[native functions](native-functions.md) in Go or Rust, has a runtime of its
own, which `build:` in `cairo.yml` describes and `cairo build` makes:

```sh
cairo ext add ldap soap                 # PHP's own extensions
cairo ext add --pecl apcu               # from PECL: the newest stable release, or apcu-5.1.28
cairo ext add --pie phpredis/phpredis   # a PIE package of Packagist's
cairo ext add --folder ext/billing      # an extension in a folder of the app
cairo build                             # .cairo/bin/cairo-runtime
```

```yaml
build:
  extensions: [ldap, soap]
  pecl: [apcu]
  pie:
    - package: phpredis/phpredis
      version: ^6.3                     # a Composer constraint; the newest stable release without one
      options: [--enable-redis-zstd]    # options of its configure
  folders:
    - path: ext/billing
  apk: [zstd-dev, zstd-static]          # Alpine packages of the libraries they link
```

`cairo ext add` pins each extension in `cairo.lock` as it adds it, and
prints the pin:

| Extension | Pinned by |
|---|---|
| PHP's own (`build.extensions`) | The release's PHP source, which the builder checks against the SHA-256 that php.net lists |
| A PECL package (`build.pecl`) | Its version, and the SHA-256 of its archive on pecl.php.net |
| A PIE package (`build.pie`) | Its commit, and the hash of its files (go.sum's `h1:`): GitHub makes the archive of a commit when it is asked, and promises the files, not the bytes |
| A folder (`build.folders`) | The app's own files |

A build compiles what the lock pins and nothing else: a name of `build:`
that has no pin stops it, and `cairo ext update` pins it. `cairo ext update
[NAME...]` also pins again, to the newest release that `cairo.yml` allows,
and says what changed. Commit the lock with `cairo.yml`. The first pin of
a PIE package is trusted as it is fetched, so read the repository and the
commit that `cairo ext add` prints before you commit it. `cairo upgrade`
keeps the pins; after a change of PHP the CLI says they were pinned for
another one.

The CLI reads Packagist's metadata itself and never runs
[PIE](https://github.com/php/pie) or pecl. Before anything is downloaded
it refuses a Zend extension (Xdebug: the
[native image](extensions.md#the-native-image) and the
[glibc binary](extensions.md#the-glibc-binary) load it as a file), a
package that is not thread-safe, not for Linux or not for the app's PHP,
and one that ships only binaries. Each source is unpacked inside its own
directory and its `config.m4` read: none of its code runs on your machine.
A PECL archive is checked against its SHA-256 before it is unpacked; a PIE
package, whose archive GitHub makes anew, by the hash of its files once it
is unpacked.
Packagist's security advisories of the pinned packages are printed at each
pin and each build, and `cairo build --strict` refuses to build with one
(PECL publishes none). A PIE package is looked up by the tagged versions
that Packagist has for its pinned commit, not by the version `cairo.lock`
names: a pin whose version is another commit's tag says so and gets that
tag's advisories, and a commit that is no tagged version makes every
advisory of the package one that may apply, which `--strict` refuses too.

`cairo ext list` shows the extensions with their pins, and the runtime's
own; `cairo ext check` names those that `composer.json` requires
(`ext-redis`) and the runtime lacks, with the command that adds each;
`cairo ext remove` takes them out of both files.

`cairo build` makes Cairo's static binary with the extensions and the
native functions in it, in the release's
[builder](native-functions.md#building-a-binary-with-your-functions),
pinned by its digest. The builder has PHP and its libraries built already,
so a build compiles the extensions and links: PHP is not built again. It
runs in two steps. The first fetches each source and checks it against its
pin; the second compiles with no network, as a user who cannot change PHP
or its libraries, and runs the binary, which must list exactly the
release's modules and the added ones and start a server. Docker is sent
the pins and the folders that `build:` names, and nothing else of the app:
no `.env`, no `.git`. Go modules (`build.go`: a module path with its
version, or a directory of the app) and a Rust package (`build.rust`) go
into the same binary.

`cairo build --debian` builds the release's
[native image](extensions.md#the-native-image) (Debian, `-trixie`) with the
same pins instead, as `cairo-app-<hash>`: for an extension that needs a
library with no static build on Alpine. Its sources are fetched and checked
the same way, and built with `docker-php-ext-install` with no network, in a
stage that the image does not keep. It has no native functions.

`cairo build` runs in Docker on every system, and needs Docker 23 or newer
(BuildKit). From then on `cairo run`, `serve`, `php` and `funcs` run the app's
runtime, and refuse to run when `build:`, the pins, the release or the PHP
changed since it was built, or a file of a folder that `build:` names (the
app's own extension, Go module or Rust package; hidden files and cargo's
`target` do not count): `cairo build` again. The builder of Cairo 0.18 and
older builds no extension, and the CLI says so: `cairo upgrade` first, or
`--debian`.

## An image for the app

```sh
cairo docker
docker build -t my-app .
docker run -p 8080:8080 my-app
```

`cairo docker` writes a `Dockerfile` for the app's release: Composer's
packages installed with `--no-dev` in a stage of their own, the build of
the app's own runtime where `build:` has one, as `cairo build` makes it,
and `CAIRO_LISTEN=:8080`. It writes a `.dockerignore` too, and leaves both
alone where they exist (`--force` writes them again).
[Docker](docker.md) says more about the image.

- `--scratch` puts the static binary on an empty image (`FROM scratch`):
  the binary, the certificates of the authorities it trusts, `/tmp` and
  the app, run as uid 1000. It is about the size of the binary (40 MB)
  and the app, and has no shell: `exec()`, `shell_exec()`, `mail()` (which
  runs sendmail) and Composer's scripts have nothing to run.
- `--debian` builds on the release's native image, with the extensions as
  `cairo build --debian` builds them.
- `--strict` refuses a pinned package with an advisory, as for
  `cairo build`.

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
| `CAIRO_CONFIG` | The app's `cairo.yml`, instead of the one here or above; its `cairo.lock` is the one beside it |
| `CAIRO_RUNTIME=docker` | Runs the runtime in Docker on Linux too |
| `CAIRO_REQUIRE_ATTESTATION` | What becomes of a download whose [attestation](#attestations) could not be checked. Unset: refused for a release that has attestations; one from before them goes by what it was published with. `1`: refused for every release. `0`: a warning for every release that has attestations |
| `GITHUB_TOKEN` | Sent to GitHub's API alone, for its rate limit; never with a download |
| `CAIRO_GITHUB_API`, `CAIRO_GITHUB_URL` | A mirror of GitHub's API and of its downloads |
| `CAIRO_PACKAGIST_URL`, `CAIRO_PECL_URL` | A mirror of Packagist and of PECL, for `cairo ext` |

The runtime's own variables ([Command line](command-line.md#environment-variables))
reach it as they are. The CLI sets `CAIRO_CONFIG` to the app's `cairo.yml`,
and `CAIRO_BINARY` to the runtime where it is not set, which the Laravel
and Octane packages read to start the runtime themselves.

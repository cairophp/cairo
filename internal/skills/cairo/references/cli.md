# The cairo CLI (cairophp/cli)

From Cairo 0.18 an app is usually run through the CLI, a separate program
from the runtime:

| | Runtime | CLI |
|---|---|---|
| Repository | cairophp/cairo | cairophp/cli |
| Runs on | Linux (amd64, arm64); Docker elsewhere | Linux, macOS, Windows |
| Installed as | `cairo-runtime` (by the CLI, in `~/.cairo`); `cairo` when installed alone or in the images | `cairo` |
| Versions | one binary per release and PHP | its own, works with every runtime from 0.18 |

How to tell which one you have: `cairo version` of the CLI prints the CLI's
version and the Cairo of the app; the runtime prints `cairo v{{version}}`.
`cairo admin` and `cairo skills publish` exist in both.

## What the CLI does with an app

- Finds the app as git finds a repository: `cairo.yml` here or above.
- `cairo.lock` (JSON, next to it): the exact release and the SHA-256 of each
  file it downloads. Commit `cairo.yml` and `cairo.lock`; never edit the lock
  by hand: a command rewrites it when it is missing or when `cairo.yml` asks
  for another release or PHP.
- On Linux, `cairo run|serve|php|funcs ...` becomes `cairo-runtime run|serve|php|funcs ...`
  of the locked release, with `CAIRO_CONFIG` set to the app's `cairo.yml`
  (same process id: signals and systemd reach the runtime).
- On macOS and Windows (or `CAIRO_RUNTIME=docker`), the same command runs in
  `ghcr.io/cairophp/cairo:<release>-php<X.Y>` with the app at `/app`, the
  servers' ports published (a `127.0.0.1` server is published on the
  machine's loopback) and the `${NAME}`s of `cairo.yml` passed in.
- Outside an app, `run`, `serve`, `php` and `funcs` use the newest runtime the CLI
  installed (Linux): `php artisan cairo:serve` and Octane still work.

## Commands

```sh
cairo init [--laravel [--octane] | --symfony] [--php 8.4] [--cairo {{minor}}] [--force] [--no-composer]
cairo install                     # the runtime of cairo.lock (Docker: pull the image)
cairo run --watch                 # the app's server (app.entry of cairo.yml); flags before the file
cairo run artisan migrate         # any script; an app on Cairo 0.20 has `cairo serve` and `cairo php` instead
cairo status | reload | drain | stop | logs [-f]   # the running server, through its admin API
cairo upgrade [VERSION]           # the app to the newest Cairo, or VERSION
cairo upgrade --cli               # the CLI itself, nothing of the app
cairo ext add ldap soap           # PHP's own extensions -> cairo.yml build.extensions
cairo ext add --pecl apcu redis-6.1.0      # PECL -> build.pecl
cairo ext add --pie phpredis/phpredis [--version ^6.3] [--option --enable-redis-zstd]   # PIE -> build.pie
cairo ext add --folder ext/billing [--option --enable-billing]   # the app's own -> build.folders
cairo ext update [NAME...] | list | check | remove NAME...
cairo build [--debian] [--strict] # the app's own runtime from build: and the pins of cairo.lock
cairo docker [--scratch | --debian] [--strict] [--force]   # Dockerfile + .dockerignore for the app
cairo gen --out gen proto/*.proto # gRPC code; needs no runtime
cairo stubs                       # composer require --dev cairophp/stubs:^<minor>
cairo skills publish [--laravel] [--symfony] [--dir DIR]
cairo doctor                      # what is missing or out of date
```

- `init` writes `cairo.yml` (listen `${CAIRO_LISTEN:-127.0.0.1:8000}`,
  threads `${CAIRO_THREADS:-auto}`), a production `php.ini`
  (`opcache.validate_timestamps = 0`, `display_errors = Off`,
  `zend.assertions = -1`, JIT commented out), `server.php` for an app with no
  framework, the lock, and adds `/.cairo/` to `.gitignore`. It never guesses
  the framework: pass the flag (with no flag it asks on a terminal, and sets
  up a plain app elsewhere). `--laravel` needs `artisan`, `--symfony`
  needs `public/index.php`.
- `upgrade` keeps `cairo.yml`'s precision (`0.19` stays a minor,
  `0.19.1` exact) and its PHP; then republishes the skills the app has,
  requires the new stubs where the app requires them, and says when
  `cairo build` is needed. Without VERSION it never moves to an older or
  the same release.
- `cairo ext add` pins each extension in `cairo.lock` as it writes
  `build:` (PECL: the archive's SHA-256; PIE: the commit and the hash of its
  files) and prints the pin. The CLI reads Packagist's metadata itself and
  never runs PIE; it refuses a Zend extension (Xdebug: the `-trixie` image
  or the glibc binary load it as a file), a package that is not
  thread-safe, not for Linux or not for the app's PHP, and one that ships
  binaries alone. `ext update` pins again and prints what changed; `ext
  check` names what `composer.json` requires (`ext-redis`) and the runtime
  lacks; Packagist's advisories of the pins are printed.
- `cairo build` compiles the pins and nothing else (a name of `build:` with
  no pin is refused: `cairo ext update` pins it) into the release's static
  binary, with `build.go` (module@version or a directory) and `build.rust`
  (a directory) in the same one, through `ghcr.io/cairophp/cairo-builder`,
  at `.cairo/bin/cairo-runtime`: the sources are fetched and checked in one
  step and compiled with no network in the next, and Docker is sent the
  pins and the folders `build:` names, nothing else of the app.
  `--debian` makes the release's `-trixie` image with the extensions
  instead (`cairo-app-<hash>`, no native functions); `--strict` refuses a
  pinned package with an advisory. Needs Docker 23+ (BuildKit). `serve`
  refuses an app runtime that is missing or older than `build:`, the pins,
  the release or the PHP: run `cairo build`. A change inside a folder of
  `build:` needs `cairo build` too.
- `docker` writes a Dockerfile with Composer's packages in their own stage
  (`--no-dev`), the build of the app's runtime when it has one,
  `ENV CAIRO_LISTEN=:8080` and `CMD ["serve"]`. `--scratch` puts the static
  binary on an empty image (CA certificates, `/tmp`, uid 1000; no shell, so
  `exec()`, `mail()` and Composer's scripts have nothing to run);
  `--debian` builds on the `-trixie` image. It leaves existing files alone
  without `--force`.

## Environment

| Variable | Effect |
|---|---|
| `CAIRO_HOME` | Runtimes and skills (default `~/.cairo`: `runtimes/<tag>/php<X.Y>/cairo-runtime`) |
| `CAIRO_RUNTIME=docker` | Docker on Linux too |
| `GITHUB_TOKEN` | Sent to GitHub's API only (rate limit) |
| `CAIRO_GITHUB_API`, `CAIRO_GITHUB_URL` | Mirrors |
| `CAIRO_PACKAGIST_URL`, `CAIRO_PECL_URL` | Mirrors of Packagist and PECL, for `cairo ext` |

The CLI sets `CAIRO_CONFIG` for the runtime, and `CAIRO_BINARY` (the
runtime's path) where it is unset: cairophp/laravel and the Octane driver
start the runtime with it.

## For an agent

- In an app with `cairo.yml`, use the CLI's commands (`cairo run`,
  `cairo install`, `cairo upgrade`), not a runtime from elsewhere: they run the
  release the app pins.
- Never download a runtime by hand for an app that has a lock: `cairo install`
  checks it against the lock, the release's `SHA256SUMS` and its
  attestation (built by Cairo's release workflow, at the commit of the
  release's tag). A warning that a release "has no attestation" is expected
  for Cairo 0.18.0 and older. A newer release is refused when it has none or
  when the check could not be made, and any release when its attestation
  does not vouch ("not vouched for"): the file may not be the release's, so
  do not work around it. Only where the network cannot reach Sigstore,
  `CAIRO_REQUIRE_ATTESTATION=0` installs by the SHA-256 with a warning;
  `=1` refuses the older releases too.
- Change versions with `cairo upgrade`, extensions with `cairo ext`, and
  rebuild with `cairo build`; they keep `cairo.yml`'s comments. Never edit
  the pins of `cairo.lock` by hand: the first pin of a PIE package is
  trusted, so show the person the repository and commit that `cairo ext
  add` printed before the lock is committed.
- Every download is verified; a checksum error is a real error, never a
  reason to skip the check.

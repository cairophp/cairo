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
- On Linux, `cairo serve|php|funcs ...` becomes `cairo-runtime serve|php|funcs ...`
  of the locked release, with `CAIRO_CONFIG` set to the app's `cairo.yml`
  (same process id: signals and systemd reach the runtime).
- On macOS and Windows (or `CAIRO_RUNTIME=docker`), the same command runs in
  `ghcr.io/cairophp/cairo:<release>-php<X.Y>` with the app at `/app`, the
  servers' ports published (a `127.0.0.1` server is published on the
  machine's loopback) and the `${NAME}`s of `cairo.yml` passed in.
- Outside an app, `serve`, `php` and `funcs` use the newest runtime the CLI
  installed (Linux): `php artisan cairo:serve` and Octane still work.

## Commands

```sh
cairo init [--laravel [--octane] | --symfony] [--php 8.4] [--cairo {{minor}}] [--force] [--no-composer]
cairo install                     # the runtime of cairo.lock (Docker: pull the image)
cairo serve --watch               # the runtime's serve, flags unchanged
cairo php artisan migrate         # the runtime's PHP command line
cairo status | reload | drain | stop | logs [-f]   # the running server, through its admin API
cairo upgrade [VERSION]           # the app to the newest Cairo, or VERSION
cairo upgrade --cli               # the CLI itself, nothing of the app
cairo ext add ldap soap           # PHP's own extensions -> cairo.yml build.extensions
cairo ext add --pecl imagick redis-6.1.0   # PECL -> build.pecl
cairo ext list | remove NAME...
cairo build                       # the app's own runtime from build:
cairo docker [--force]            # Dockerfile + .dockerignore for the app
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
- `build:` and `cairo build`: extensions make the app's runtime an image
  (the release's `-trixie` native image + the extensions, `cairo-app-<hash>`);
  `build.go` (module@version or a directory) or `build.rust` (a directory)
  make it a binary through `ghcr.io/cairophp/cairo-builder`, at
  `.cairo/bin/cairo-runtime`. Not both: a static binary loads no extension.
  `serve` refuses an app runtime that is missing or older than `build:`,
  the release or the PHP: run `cairo build`.
- `docker` writes a Dockerfile with Composer's packages in their own stage
  (`--no-dev`), the app's runtime when it has one, `ENV CAIRO_LISTEN=:8080`
  and `CMD ["serve"]`; it leaves existing files alone without `--force`.

## Environment

| Variable | Effect |
|---|---|
| `CAIRO_HOME` | Runtimes and skills (default `~/.cairo`: `runtimes/<tag>/php<X.Y>/cairo-runtime`) |
| `CAIRO_RUNTIME=docker` | Docker on Linux too |
| `GITHUB_TOKEN` | Sent to GitHub's API only (rate limit) |
| `CAIRO_GITHUB_API`, `CAIRO_GITHUB_URL` | Mirrors |

The CLI sets `CAIRO_CONFIG` for the runtime, and `CAIRO_BINARY` (the
runtime's path) where it is unset: cairophp/laravel and the Octane driver
start the runtime with it.

## For an agent

- In an app with `cairo.yml`, use the CLI's commands (`cairo serve`,
  `cairo php`, `cairo upgrade`), not a runtime from elsewhere: they run the
  release the app pins.
- Never download a runtime by hand for an app that has a lock: `cairo install`
  checks it against the lock, the release's `SHA256SUMS` and its
  attestation (built by Cairo's release workflow). A warning that a release
  "has no attestation" is expected for Cairo 0.18 and older; a refusal
  ("not vouched for") means the file is not the release's: do not work
  around it. `CAIRO_REQUIRE_ATTESTATION=1` makes every missing check a
  refusal (for CI).
- Change versions with `cairo upgrade`, extensions with `cairo ext`, and
  rebuild with `cairo build`; they keep `cairo.yml`'s comments.
- Every download is verified; a checksum error is a real error, never a
  reason to skip the check.

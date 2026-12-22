# Docker

The official image is `ghcr.io/cairophp/cairo`, for amd64 and arm64. It is
the release's static binary on Alpine, and nothing else: PHP, opcache and
the extensions are inside the binary
([what the release binary has](building.md)). There is one image for each PHP
that Cairo supports, 8.3, 8.4, 8.5 and 8.6, and the plain tags have the
newest of them.

The binary contains the [Mercure hub](mercure.md), which is licensed under
the AGPL-3.0 and not, like Cairo, under Apache-2.0. The licenses are in the
image, in `/usr/share/licenses/cairo`.

| Tag | What it follows |
|---|---|
| `0.19.0` | That release with the newest PHP, never moved |
| `0.19` | The newest `0.19.x` with the newest PHP |
| `latest` | The newest release with the newest PHP |
| `0.19.0-php8.4` | That release with PHP 8.4, never moved |
| `0.19-php8.4` | The newest `0.19.x` with PHP 8.4 |
| `php8.4` | The newest release with PHP 8.4 |

The same goes for `php8.3`, `php8.5` and `php8.6`. Releases up to 0.6.0 have
one image, with PHP 8.5, under the plain tags only.

Before 1.0 a minor version may change the PHP API ([Stability](stability.md)),
so build on `0.19`, not on `latest`. The plain tags move to a new PHP when
Cairo adds one: to keep your PHP too, build on `0.19-php8.6`.

## Checking an image

A tag such as `latest`, `0.19` or `php8.4` moves to each new release, and
even `0.19.0` names whatever was pushed under it last. The digest is the
image's fixed name: `docker buildx imagetools inspect
ghcr.io/cairophp/cairo:0.19.0-php8.4` shows it, and
`FROM ghcr.io/cairophp/cairo:0.19.0-php8.4@sha256:…` builds on that image
and no other. A lock of the [cairo CLI](cairo-cli.md) names the images by
their digests.

From 0.19.0 on, each image has GitHub's build provenance
beside it in the registry: the image workflow made it at the commit of the
release's tag. Check it with GitHub's CLI, `gh`, as the cairo CLI does:

```sh
gh attestation verify oci://ghcr.io/cairophp/cairo:0.19.0-php8.4 --repo cairophp/cairo \
    --signer-workflow cairophp/cairo/.github/workflows/image.yml \
    --source-ref refs/tags/v0.19.0
```

The images of 0.18.0 and before have no attestation (the command answers
that none was found). The cairo CLI takes the images of 0.18.0 by the
digests they were published with, which it carries, and refuses another
image under their tags.

With PHP 8.3 the server [cannot see opcache's restart
coming](supervision.md#when-opcache-has-to-restart) and the threads of a
[reload](reload.md) do not use opcache: prefer 8.4 or newer.

An app that needs more extensions puts a static binary of its own into this
image, with them built in (`cairo ext add`, then `cairo build` or
`cairo docker` of the [cairo CLI](cairo-cli.md#extensions-and-native-functions)),
or builds on the native image, which is Cairo on the official `php` image:
[Adding PHP extensions](extensions.md). `cairo docker --scratch` writes an
image with no base at all: the binary, the certificates of the authorities
it trusts, `/tmp` and the app, run as uid 1000, with no shell.

An app with [native functions](native-functions.md), Go code that its PHP
calls, puts a binary of its own into this image, made by the builder image
`ghcr.io/cairophp/cairo-builder` (from 0.14):
[Building a binary with your functions](native-functions.md#building-a-binary-with-your-functions).

## An image for your app

```dockerfile
FROM ghcr.io/cairophp/cairo:0.19
COPY --chown=cairo:cairo . /app
```

```sh
docker build -t my-app .
docker run -p 8080:8080 my-app
```

The image's working directory is `/app` and it runs `cairo serve` there:
the `app.entry` of the app's [cairo.yml](configuration.md), or else
`server.php` (before 0.18 it ran `cairo serve server.php`). Make the server
listen on all interfaces (`$app->http(':8080')`, or in cairo.yml
`listen: ${CAIRO_LISTEN:-127.0.0.1:8000}` with `ENV CAIRO_LISTEN=:8080` in
the image), not on `127.0.0.1`, or the published port reaches nothing. To serve another file
or pass flags, give the command: `docker run my-app serve app/server.php
--threads 4`. `docker run ghcr.io/cairophp/cairo:0.19 version` prints the
version.

From 0.18 the binary is also `/usr/local/bin/cairo-runtime`, the name the
[cairo CLI](cairo-cli.md) gives it. `cairo docker` of the CLI writes a
Dockerfile like the ones below for an app, with its own runtime where
`cairo.yml` has a `build:`.

The process runs as the user `cairo` (uid 1000), not as root. Copy your files
with `--chown=cairo:cairo` when the app writes to its own directory (logs, a
cache, uploads), and mount volumes that uid 1000 may write to. A port below
1024 needs `USER root` in your Dockerfile; publishing `-p 80:8080` does not.

The image is also PHP's command line ([PHP command line](cli.md)): the
binary runs scripts as `cairo php`, and `/usr/local/bin/php` is a link to it.
So the commands of your app run in the same image as the app:

```sh
docker run --rm my-app php artisan migrate --force      # runs: cairo php artisan migrate --force
docker run --rm my-app php bin/console cache:warmup
```

In Kubernetes that is an init container or a Job with
`args: ["php", "artisan", "migrate", "--force"]`, and a queue worker is a
Deployment of the same image with `args: ["php", "artisan", "queue:work"]`.

Install Composer packages when you build the image. Composer is a PHP
script, so it runs on the image as well, with the extensions the app will
have:

```dockerfile
FROM ghcr.io/cairophp/cairo:0.19
COPY --from=composer:2 /usr/bin/composer /usr/local/bin/composer
COPY --chown=cairo:cairo . /app
RUN php /usr/local/bin/composer install --no-dev --prefer-dist
```

Composer unpacks archives with PHP's zip extension here, since Alpine has no
`unzip` and no `git` until you add them (`USER root`, `apk add --no-cache git
unzip`, `USER cairo`). To keep Composer out of the final image, install in a
build stage and copy `vendor/` over:

```dockerfile
FROM composer:2 AS vendor
WORKDIR /app
COPY composer.json composer.lock ./
RUN composer install --no-dev --no-scripts --prefer-dist

FROM ghcr.io/cairophp/cairo:0.19
COPY --chown=cairo:cairo . /app
COPY --from=vendor --chown=cairo:cairo /app/vendor /app/vendor
```

Cairo stops gracefully on `SIGTERM`, which is what `docker stop` and
Kubernetes send: it finishes the requests in flight for up to `--grace`
(30 s). Give the container at least that long (`docker stop -t 35`,
`terminationGracePeriodSeconds`).

A CPU limit (`docker run --cpus=2`, a limit in Kubernetes) sets the number
of PHP threads of an app that names none: Cairo starts one request thread
for each CPU of the limit, rounded up and 2 at least, and as many for
`offload()`. With `--cpus=2` on a 12-CPU host that is 2 and 2. Up to Cairo
0.16.0 it was one for each CPU of the machine, 12 and 12 there, each with
the app booted in it.

| Container | Request threads | Offload threads |
|---|---|---|
| No limit, 4 CPUs | 4 | 4 |
| `--cpus=2` | 2 | 2 |
| `--cpus=1.5` | 2 | 2 |
| `--cpus=1` or less | 2 | 2 |

Three things the limit does not tell Cairo:

- A CPU *request* in Kubernetes with no limit, and CPU shares
  (`--cpu-shares`): the container may use every CPU, so that is what is
  counted. Name the number (`$app->threads(4)`, `--threads 4`).
- Memory. Each thread boots the app and has its own `memory_limit`: where
  memory is what is short, name fewer threads than CPUs.
- [Isolated and classic mode](modes.md), where a thread runs one request at
  a time and an app that waits on its database wants more threads than
  CPUs: name the number there in any case.

With `GOMAXPROCS` set in the environment, Cairo leaves Go's processors as
you set them and counts the machine's CPUs for the threads, as before.

## Huge pages

`cairo serve` asks the kernel for pages of 2 MiB for the part of opcache's
memory that is in use: the compiled scripts and the JIT's code, which every
request walks through. The CPU finds memory through a small cache that
covers 512 times more with such pages, and a framework's request runs
through megabytes of code. Measured with two servers side by side: a
Laravel request costs 6% less CPU, a Symfony page 2 to 3% less, and a plain
PHP page the same as before.

- It needs transparent huge pages on the host at `madvise` or `always`
  (`cat /sys/kernel/mm/transparent_hugepage/enabled`), which is what most
  distributions ship, and Linux 6.1. A container has its host's setting.
  Otherwise nothing changes and nothing is logged.
- It costs a few MiB of memory, because a huge page that is partly used is
  wholly there. `--huge-pages=false` or `CAIRO_HUGE_PAGES=off` turns it off.
- To see it: `grep ShmemPmdMapped /proc/$(pidof cairo)/smaps_rollup` shows
  the memory of the server that is on huge pages.
- PHP's heaps stay on small pages: on huge pages they measured nothing more
  for a Laravel, a Symfony or a plain PHP page. PHP's own switch for them,
  `USE_ZEND_ALLOC_HUGE_PAGES=1` in the server's environment, still works.

`cairo serve` runs its code from huge pages too: Go's, Cairo's and PHP's,
in the binary or, in the `-trixie` images, in `libphp.so`. The CPU keeps the
addresses of a few hundred pages of code at hand, and a request runs through
more code than that on pages of 4 KiB, so as the server starts, before
anything else runs, it copies its code into memory on huge pages and runs it
from there.
Measured with two static binaries side by side: 2.4 to 3.6% less CPU on a
Laravel and a Symfony page, 1.3 to 2.3% on a plain PHP page.

- The copy is the server's own memory: 28 MiB for the static binary, once
  more for each server on the machine. A server's RSS grew by 9 to 12 MB,
  because the pages of the file that it ran its code from were counted in
  it before. It starts in the same time.
- It needs transparent huge pages at `madvise` or `always` too, but not
  Linux 6.1. `--huge-pages=false` or `CAIRO_HUGE_PAGES=off` leaves the code
  in its files, and `cairo php` always does.
- A newer kernel can map a file's code on huge pages by itself, where its
  cache of the file holds pages that large (a file that was just written,
  on a file system that caches in large folios). Then the server leaves
  that code there and makes no copy of it.
- To see it: the code that moved is the mapping named `[anon:cairo code]`
  in `/proc/$(pidof cairo)/maps` (a kernel without names for memory shows
  it with none), and its `AnonHugePages` in `smaps` is how much of it is on
  huge pages.
- A tool that finds code by its file finds none for code that moved: a
  profiler (`perf`, and the eBPF profilers that run for a whole machine,
  such as Parca and Pyroscope) has no symbols for it, and a probe on a
  function of the binary (a uprobe, `bpftrace`) is not reached. Profile or
  trace a server started with `--huge-pages=false`.
- A security agent that reports executable memory with no file behind it
  reports this copy. It is the binary's own code, byte for byte; turn the
  move off where such a report is not wanted. So do the tools that measure
  or check code by its file, such as IMA, which see none for it.
- A core dump of the server holds the copy: about 28 MiB more for the static
  binary. Where core dumps are kept, or such tooling runs, start the server
  with `--huge-pages=false`.
- Where the copy cannot be made, the server logs
  `cairo: the code stays on pages of 4 KiB` and runs as before. A system
  that allows no new executable memory (systemd's
  `MemoryDenyWriteExecute=yes`, SELinux's `deny_execmem`) is such a case,
  and there PHP's JIT must be off too (`opcache.jit=disable`), or the
  server does not start.

## Laravel in the image

Laravel runs on Cairo through Octane and the
[Cairo driver](https://github.com/cairophp/octane). Octane's own start
command, `php artisan octane:start`, runs on the binary too, but it is a
second process that starts Cairo and passes signals on. In the image, start
the server file that the command would start, with its settings in the
environment:

```dockerfile
FROM ghcr.io/cairophp/cairo:0.19
COPY --chown=cairo:cairo . /app
ENV LARAVEL_OCTANE=1 \
    APP_BASE_PATH=/app \
    CAIRO_OCTANE_HOST=0.0.0.0 \
    CAIRO_OCTANE_PORT=8080 \
    CAIRO_OCTANE_PUBLIC_PATH=/app/public
CMD ["serve", "vendor/cairophp/laravel-octane/bin/cairo-worker.php"]
```

`CAIRO_OCTANE_MODE=fibers`, `CAIRO_OCTANE_CONCURRENCY`, `CAIRO_OCTANE_WORKERS`
and `CAIRO_OCTANE_MAX_REQUESTS` are the command's `--mode`, `--concurrency`,
`--workers` and `--max-requests`. Cairo is then the container's own process,
so `docker stop` reaches it without a command in between. Migrations, queue
workers and the scheduler run from the same image:

```sh
docker run --rm my-app php artisan migrate --force
docker run -d my-app php artisan queue:work
docker run -d my-app php artisan schedule:work
```

## macOS and Windows

Cairo runs on Linux only ([supported platforms](install.md#supported-platforms)).
On macOS and Windows the [cairo CLI](cairo-cli.md) runs it in Docker for
you: `cairo serve` there starts the app's image with the app mounted and
its ports published. Without the CLI, develop in Docker with your project
mounted:

```sh
docker run --rm -it -p 8080:8080 -v "$PWD":/app ghcr.io/cairophp/cairo:0.19
```

Docker Desktop runs the arm64 image on Apple silicon and the amd64 image on
Intel machines. Cairo keeps your code in memory, so restart the container
after you change a file.

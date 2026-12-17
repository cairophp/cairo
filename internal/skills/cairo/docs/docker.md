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
| `0.18.0` | That release with the newest PHP, never moved |
| `0.18` | The newest `0.18.x` with the newest PHP |
| `latest` | The newest release with the newest PHP |
| `0.18.0-php8.4` | That release with PHP 8.4, never moved |
| `0.18-php8.4` | The newest `0.18.x` with PHP 8.4 |
| `php8.4` | The newest release with PHP 8.4 |

The same goes for `php8.3`, `php8.5` and `php8.6`. Releases up to 0.6.0 have
one image, with PHP 8.5, under the plain tags only.

Before 1.0 a minor version may change the PHP API ([Stability](stability.md)),
so build on `0.18`, not on `latest`. The plain tags move to a new PHP when
Cairo adds one: to keep your PHP too, build on `0.18-php8.6`.

With PHP 8.3 the server [cannot see opcache's restart
coming](supervision.md#when-opcache-has-to-restart) and the threads of a
[reload](reload.md) do not use opcache: prefer 8.4 or newer.

An app that needs more extensions builds on the native image instead, which
is Cairo on the official `php` image: [Adding PHP extensions](extensions.md).

An app with [native functions](native-functions.md), Go code that its PHP
calls, puts a binary of its own into this image, made by the builder image
`ghcr.io/cairophp/cairo-builder` (from 0.14):
[Building a binary with your functions](native-functions.md#building-a-binary-with-your-functions).

## An image for your app

```dockerfile
FROM ghcr.io/cairophp/cairo:0.18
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
--threads 4`. `docker run ghcr.io/cairophp/cairo:0.18 version` prints the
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
FROM ghcr.io/cairophp/cairo:0.18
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

FROM ghcr.io/cairophp/cairo:0.18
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

## Laravel in the image

Laravel runs on Cairo through Octane and the
[Cairo driver](https://github.com/cairophp/octane). Octane's own start
command, `php artisan octane:start`, runs on the binary too, but it is a
second process that starts Cairo and passes signals on. In the image, start
the server file that the command would start, with its settings in the
environment:

```dockerfile
FROM ghcr.io/cairophp/cairo:0.18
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
docker run --rm -it -p 8080:8080 -v "$PWD":/app ghcr.io/cairophp/cairo:0.18
```

Docker Desktop runs the arm64 image on Apple silicon and the amd64 image on
Intel machines. Cairo keeps your code in memory, so restart the container
after you change a file.

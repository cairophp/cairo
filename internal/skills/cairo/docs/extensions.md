# Adding PHP extensions

The default release binary has a fixed set of extensions
([Building](building.md)). It cannot load more at run time: it is a static
program, and a static program on musl has no `dlopen()`. There are three
ways to give an app the extensions it needs, each with PHP's own tools:

| | The native image | The glibc binary | A static binary of your own |
|---|---|---|---|
| What it is | Cairo built against the official `php` image's own PHP | The release binary, linked against glibc, which loads extensions | The static binary with more extensions built in |
| How you add one | `docker-php-ext-install`, `pecl install` or `install-php-extensions` in your Dockerfile, as for any `php` image | `phpize`, `./configure`, `make install` with its kit | `cairo ext add`, then `cairo build`, with the builder image |
| Runs on | Docker (Debian trixie) | Any Linux with glibc 2.38 or newer | Any Linux, `FROM scratch` too |
| Extensions | Shared (`.so`), loaded at start like PHP's | Shared (`.so`), loaded at start like PHP's | Linked in |

Pick the native image when the app needs extensions and runs in a
container. Pick the glibc binary on a server or VM, or in an image of your
own. Pick a static binary of your own when it must be one file with no libc.

Whichever you use, an extension must build for the PHP version (a PECL
release says which it supports) and be thread-safe: Cairo runs PHP in
threads. An extension that opens its own sockets blocks the PHP thread
while it waits, in fiber mode, unless it is on Cairo's list. The common
ones (memcached, the MongoDB driver, amqp and more) are
[listed once they are loaded](nonblocking.md#extensions-that-are-listed-once-they-are-loaded),
and the app lists any other with [`nonBlocking()`](nonblocking.md).
[Which level each extension can take](extension-levels.md) goes through
them one by one. A tracer or a profiler has a page of its own:
[Datadog and other tracing extensions](datadog.md).

## The native image

`ghcr.io/cairophp/cairo` with `-trixie` behind the tag is Cairo built against
the official [`php`](https://hub.docker.com/_/php) image of the same PHP:
`php:8.4-zts-trixie` for PHP 8.4, `php:8.6-cli-trixie` for 8.6 (8.6's images
are thread-safe). Its PHP, its php.ini directory and its tools are the `php`
image's, so an extension goes in the way the `php` image documents:

```dockerfile
FROM ghcr.io/cairophp/cairo:0.19-php8.5-trixie
USER root
RUN docker-php-ext-install pdo_mysql intl \
    && pecl install redis \
    && docker-php-ext-enable redis
USER cairo
COPY --chown=cairo:cairo . /app
```

Installing needs root, and the image runs as `cairo` (uid 1000): switch to
root for it and back. `cairo php -m` lists what is loaded, and the server's
threads load the same.

| Tag | What it follows |
|---|---|
| `0.19.0-php8.4-trixie` | That release with PHP 8.4, never moved |
| `0.19-php8.4-trixie` | The newest `0.19.x` with PHP 8.4 |
| `php8.4-trixie` | The newest release with PHP 8.4 |
| `0.19-trixie`, `trixie` | The same, with the newest PHP |

The same goes for `php8.3`, `php8.5` and `php8.6`. The image starts as the
Alpine one does ([Docker](docker.md#an-image-for-your-app)): it runs
`cairo serve server.php` in `/app`, as the user `cairo`. `php` in it is the
`php` image's own command line, not Cairo's: run the app's commands with
`cairo php`, as in `docker run --rm my-app php artisan migrate`, where `php`
is the argument that the image's `cairo` takes.

The `php` image has fewer extensions than the release binary. It has
opcache (Cairo loads it), curl, openssl, sodium and PDO with SQLite, but not
mbstring, intl, gd, zip, bcmath, pcntl, mysqli or PDO MySQL until you add
them; Cairo's native image adds `pdo_pgsql`. `cairo php -m` lists what yours has.

## The glibc binary

Each release has, next to the static binaries, one for glibc of each PHP
and architecture: `cairo-php8.5-linux-amd64-gnu` and so on, and
`cairo-linux-amd64-gnu` with the newest PHP. It has the same PHP and the same
extensions as the static binary, and it is static too except for glibc, which
it uses from the system: that is what lets it load an extension. It needs
glibc 2.38 or newer (Debian 13, Ubuntu 24.04, RHEL 10 and the distributions
of their time), and runs on any of them. Up to Cairo 0.18 it was built on
Debian 12 and needed glibc 2.36: on Debian 12, use the static binary or an
image.

An extension must be built for exactly that PHP, so the release has a kit
next to each glibc binary, `cairo-php8.5-linux-amd64-gnu-dev.tar.gz`: that
PHP's headers, `php-config` and `phpize`, unpacked in `/opt/cairo/php8.5`.
`install.sh` installs both:

```sh
curl -fsSL https://raw.githubusercontent.com/cairophp/cairo/main/install.sh | CAIRO_LIBC=gnu CAIRO_PHP=8.5 bash
```

Then build the extension from its sources, as for any PHP, with the kit's
`phpize` and `php-config` (the build needs a C compiler and autoconf):

```sh
curl -fsSL https://pecl.php.net/get/redis | tar -xz && cd redis-*/
/opt/cairo/php8.5/bin/phpize
./configure --with-php-config=/opt/cairo/php8.5/bin/php-config
make && sudo make install       # into /opt/cairo/php8.5/lib/php/extensions/...
cairo php -d extension=redis -m | grep redis
```

`make install` puts the `.so` in the kit's extension directory, where
`extension=redis` finds it by name; an absolute path works from anywhere.
To load it everywhere, in servers and in `cairo php`, put `extension=redis`
in `/opt/cairo/php8.5/lib/php.ini`, the php.ini the binary reads when none
is named. Another one goes with `--php-ini` or `CAIRO_PHP_INI`
([PHP settings](building.md)). The binary never reads the system PHP's
php.ini.

A library that the extension links (imagick's ImageMagick, for example) is
the system's, as for any extension. One that the binary has inside it too,
such as OpenSSL or libxml2, is the binary's for the extension as well: an
extension built against another major version of it may fail. CI builds
the glibc binary of each PHP and architecture, builds shmop with its kit,
and loads it in `cairo php` and in a server.

## A static binary with more extensions

The [cairo CLI](cairo-cli.md#extensions-and-native-functions) builds one
for an app. It pins each extension in `cairo.lock` as you add it, and
`cairo build` compiles them into the release's static binary:

```sh
cairo ext add soap                       # PHP's own
cairo ext add --pecl mailparse           # from PECL
cairo ext add --pie phpredis/phpredis    # a PIE package of Packagist's
cairo ext add --folder ext/billing       # an extension in a folder of the app
cairo build                              # .cairo/bin/cairo-runtime
cairo docker --scratch                   # an image of the binary and the app alone
```

The build runs in the release's builder image, which has PHP and its
libraries built already: it compiles the extensions and links the binary,
and PHP is not built again. Each extension is built as PHP builds its own
(phpize, then configure with the options it declares), as a module of the
binary, in the order the lock lists them. The build stops when one defines
a name that the binary or another extension defines too, which the linker
would otherwise settle by taking one of the two. The binary is then run:
`php -m` must list exactly the release's modules and the added ones, each
answers `php --ri`, and a server starts on four threads. `cairo version`
names each extension with what pinned it.

What the build is safe against:

- **A source that is not its pin.** A PECL archive is checked against its
  SHA-256, a PIE package against the hash of its commit's files, PHP's own
  source against the SHA-256 that php.net lists; an archive is unpacked
  inside its own directory, with no link and bounded sizes.
- **A package manager's code.** Cairo reads Packagist's metadata itself
  and runs neither PIE nor pecl. Before anything is downloaded it refuses a
  Zend extension (Xdebug: the [native image](#the-native-image) and the
  [glibc binary](#the-glibc-binary) load it as a file), a package that is
  not thread-safe, not for Linux or not for the app's PHP, and one that
  ships only binaries.
- **An extension's build reaching out.** The sources are fetched in one
  step; `configure` and `make` run in the next with no network, as a user
  who cannot change PHP or its libraries.
- **The build reading the app.** Docker is sent the pins and the folders
  that `build:` names: no `.env`, no `.git`.
- **Known vulnerabilities.** Packagist's advisories of the pinned PIE
  packages are printed, by the tagged versions that Packagist has for the
  pinned commit (a pin whose version label is another commit's says so);
  `--strict` refuses to build with one, and with one that may apply: an
  advisory whose affected versions it cannot read, and every advisory of
  a package pinned at a commit that is no tagged version. It is named,
  for you to check. PECL publishes none.

A library that an extension links needs its static version on Alpine: name
its packages in `build.apk` of `cairo.yml` (`zstd-dev`, `zstd-static`). An
extension whose library has no static build there goes on the native image
instead: `cairo build --debian` builds the same pins on it.

Without the CLI, the builder takes the lock itself, in the same two steps:

```dockerfile
FROM ghcr.io/cairophp/cairo-builder:0.19-php8.6 AS build
COPY cairo.lock /app/cairo.lock
COPY ext/ /app/ext/
USER builder
RUN ["cairo-build", "fetch", "--extensions", "/app/cairo.lock"]
RUN --network=none ["cairo-build", "--extensions", "/app/cairo.lock", "-o", "/work/out/cairo"]
```

`cairo-build fetch` takes the same arguments as the build, without `-o`,
and does all that needs the network. `--with` and `--with-rust` add
[native functions](native-functions.md#building-a-binary-with-your-functions)
to both. The builder of Cairo 0.18 and older has no `--extensions`.

### With Dockerfile.static

`Dockerfile.static` in the Cairo repository builds PHP again, with more
extensions in it, from three build arguments. It is the slow way: PHP is
compiled again, and the first time its libraries too (about a quarter of
an hour on four cores). It is for a binary of your own outside an app:

| Argument | What it adds |
|---|---|
| `EXTRA_EXTENSIONS` | Flags for PHP's `configure`: PHP's own extensions that are off by default (`--enable-shmop`, `--with-xsl`), and the flag of each PECL package below |
| `PECL_EXTENSIONS` | PECL packages as `name-version=sha256`, with the SHA-256 of the package's archive (`apcu-5.1.28=ca9c1820…`), fetched from pecl.php.net, checked, and built into PHP's sources. `sha256sum` of the `.tgz` from `https://pecl.php.net/get/apcu-5.1.28.tgz` gives it; a package with no sum or another one stops the build |
| `APK_PACKAGES` | Alpine packages the build needs for them: the `-dev` and `-static` packages of their libraries |

```sh
git clone https://github.com/cairophp/cairo && cd cairo
docker build -f Dockerfile.static --output dist \
  --build-arg PHP_VERSION=8.5.14 \
  --build-arg PECL_EXTENSIONS="apcu-5.1.28=ca9c1820810a168786f8048a4c3f8c9e3fd941407ad1553259fb2e30b5f057bf" \
  --build-arg EXTRA_EXTENSIONS="--enable-apcu --enable-shmop" .
./dist/cairo php -m
```

A PECL package is built in, so it needs the version that builds with that
PHP; APCu 5.1.28, the newest, does not build with PHP 8.6 yet. A library it
links must have a static version on Alpine. CI builds a binary with APCu and
shmop and uses both.

`dist/cairo` is then a binary like the release's, with your extensions in it:
put it in your image as the official image does (`COPY dist/cairo
/usr/local/bin/cairo` on Alpine, or `FROM scratch`).

# Building

Cairo links against a thread-safe (ZTS) libphp, built with `--enable-embed`
for the library, and runs PHP as its own SAPI: `PHP_SAPI` is `cairo`.

```sh
make php            # builds PHP 8.3 (ZTS, embed) into /opt/php-zts
make build          # bin/cairo
make test           # unit + end-to-end tests (set CAIRO_TEST_MYSQL to include PDO MySQL)
make run            # serves examples/greeter
```

Or with Docker: `docker build -t cairo . && docker run -p 8080:8080 -p 9000:9000 cairo`.

`make php` builds PHP with opcache and the extensions most applications
expect: mbstring, intl, openssl, sodium, zip, gd (JPEG, WebP, FreeType), bcmath,
gmp, calendar, exif, sockets, pcntl ([for scripts](cli.md#signals)), iconv, zlib, bz2, curl, PDO with MySQL and SQLite,
mysqli, sqlite3, and PHP's defaults (ctype, dom, fileinfo, filter, json,
session, simplexml, tokenizer, xml and the rest). `scripts/build-php.sh` lists
the system packages they need.

Opcache is loaded as a Zend extension at startup, so scripts are compiled once
per process and shared by all PHP threads. It does not accept the cairo SAPI by
name, so Cairo presents itself under another name only while opcache starts;
`PHP_SAPI` is still `cairo`. Its usual ini settings apply, and `CAIRO_OPCACHE=0`
leaves it out.

The server also turns on opcache's JIT where PHP has it built in: the
tracing JIT, with `opcache.jit_buffer_size = 64M`. PHP 8.4 and
later leave the JIT off by default, but a server that runs the same code for
hours gains from it: Laravel through Octane in isolated mode served 12% more
requests, and a real API request 5 to 12% more, for 11 to 24 MB more memory.
These are defaults: a `php.ini` that sets either line keeps its value, so
`opcache.jit = disable` turns it off. The static binary before PHP 8.5 has no
JIT (see below), and `cairo php` leaves opcache to `opcache.enable_cli` as
PHP does. An extension that replaces `zend_execute_ex()`, such as some
profilers, makes opcache turn the JIT off and log a warning; set
`opcache.jit = disable` to keep that quiet.

From PHP 8.4 the default is `opcache.jit = 1054`, and `tracing` before.
`1054` is `tracing` (which is `1254`) without the local variables that
compiled code keeps in CPU registers. PHP 8.4 to 8.6 have a bug there
([php-src#24445](https://github.com/php/php-src/issues/24445)): when a
function of PHP's own throws inside compiled code, a `catch` in the same
function can read an old value of a local variable, or find it unset, and
nothing reports it. Without the registers the pages that were measured cost
the same (a plain PHP page, a Laravel and a Symfony page, each within 1% of
CPU). A `php.ini` that sets `opcache.jit` to `tracing`, `on` or a number
whose second digit is not `0` has the bug again, on Cairo as under PHP-FPM:
leave the line out until a PHP release has the fix.

PHP settings come from a php.ini: `cairo run --php-ini FILE` (or
`CAIRO_PHP_INI`, or `PHPRC`), otherwise PHP's own search, never the current
directory. Without one, errors are logged and not displayed. PHP's log lines
(errors, warnings, `error_log()`) go to Cairo's logger with `source=php`,
unless `error_log` names a file. `max_execution_time` and `max_input_time`
stay off whatever the ini says, because each PHP thread runs one long request;
request deadlines come from `Middleware::timeout()` and gRPC deadlines. So
does `opcache.huge_code_pages`, in `cairo run` and in `cairo php`: Cairo puts
its own code on huge pages itself (`--huge-pages`). `dl()` is not available. A
server starts with mysqlnd's statistics off, which a php.ini can turn on
again: [mysqlnd's statistics are off](mysql.md#mysqlnds-statistics-are-off).

An `open_basedir` can list the app's folders alone (from 0.21): the server
needs no entry for its own PHP files, for the uploads it keeps ([Request
bodies, forms and uploads](http-server.md#request-bodies-forms-and-uploads))
or for the php.ini it reads. A TLS client's certificate and key are held to
it, as under PHP ([the context's `ssl`
options](tls.md#the-contexts-ssl-options)), and so are the certificate and the
key of `Cairo\Net\listen()` and of a `Cairo\Grpc\Client`, and the `.proto`
files that such a client names ([Cairo\Net](net.md), [gRPC](grpc.md)). The
setting is a safety net, as it is under PHP, and no wall around code that you
do not trust: PHP's own functions and the functions that these pages describe
obey it. Cairo's internal functions (`Cairo\Internal\...`, `cairo_...()`),
which an app has no reason to call, are not held to it, and neither are the
folders and files that `server.php` declares for the server itself
(`static()`, `scripts()`, `sendfile()`, the server's certificate).

`disable_functions` can list what the guides for a hardened php.ini name (from
0.21): the functions that run commands, and `chdir`, `chmod`, `umask`,
`ini_set`, `ini_restore`, `ini_alter`, `error_log` and `parse_ini_file`. The
server's own PHP code calls none of them, in a server and in a script.
`$file->moveTo()` is `move_uploaded_file()`: keep that one enabled where the
app moves uploads.

For any other name on the list, read the server's log at its start (from
0.21). PHP takes a disabled function away before any PHP code runs, the
server's own included, and a request that reaches a line which calls it ends
with "Call to undefined function". So a server writes a warning as it starts
for each listed function that its own PHP code calls, with the classes that
call it. For `move_uploaded_file`:

```
level=WARN msg="disable_functions names a function that Cairo's own PHP code calls: a call of it ends with \"Call to undefined function\"" function=move_uploaded_file "called by"=Cairo\Http\UploadedFile
```

The setting counts whether a php.ini or `cairo.yml` has it. `cairo php`
writes no such line.

Requirements: Go 1.27+, a C toolchain, the -dev packages listed in `scripts/build-php.sh`, and PHP 8.1 or newer (fibers).

## One static binary

```sh
make static         # docker build -f Dockerfile.static --output dist .
./dist/cairo run server.php
```

`dist/cairo` holds Cairo, PHP and every extension above, linked against musl
with no shared libraries, so it runs on any Linux of the same CPU
architecture, including `FROM scratch` images. It uses PHP 8.6 with opcache
built in; pass `--build-arg PHP_VERSION=8.4.29` for another PHP, 8.3 or newer.
Before PHP 8.5 opcache can only be built as a shared extension, which a
static binary cannot load, so the build patches PHP to build it in, with
[static-php-cli](https://github.com/crazywhalecc/static-php-cli)'s patches,
and leaves its JIT out. CI builds it with each PHP that the releases ship and
runs the end-to-end tests against each.
`scripts/build-static.sh` does the work and also runs outside Docker on Alpine.
The binary cannot load extensions at run time, but a build can add more
([a static binary with more extensions](extensions.md#a-static-binary-with-more-extensions)).
`docker build -f Dockerfile.gnu --output dist .` builds the same binary on
Debian 13 with glibc left shared, which loads extensions, and the kit to
build them, `dist/cairo-dev.tar.gz` ([the glibc binary](extensions.md#the-glibc-binary)).
The musl binary's allocator is mimalloc, hardened, in the place of musl's,
which takes one lock for all threads: an answer of 100 KiB costs 18% less CPU
with it, one of 1 MiB 38%, a page with a query 3 to 5%, for 4 MB more memory
with 2 PHP threads and 15 to 20 MB with 16. The glibc binary keeps glibc's
allocator.
A release's binaries have a PHP that gcc compiled with a profile
(profile-guided optimization): the counts of a run of Cairo's own training
pages, so PHP's code is laid out for what a request runs. A Laravel page
costs 1.5 to 3% less CPU with it on musl and 4 to 5% on glibc, a Symfony page
2 to 3% and 3 to 5%, a plain PHP page 1 to 2% and 2 to 3%. `make static`
builds without one. `scripts/pgo-profiles` in the Cairo repository names the
profile of each PHP, libc and architecture by its digest, and a build takes
it as `PGO_PROFILE`:

```sh
docker build -f Dockerfile.static --output dist \
  --build-arg PGO_PROFILE="$(scripts/pgo-profile.sh 8.6.1 musl amd64)" .
```

A profile fits one build of PHP. The build stops when the profile is of
another compiler or another PHP, or when a function of PHP is not the code
that was counted, so a build that changes PHP (`PHP_VERSION`,
`EXTRA_EXTENSIONS`) takes none. `cairo version` names the profile that a
binary's PHP was compiled with.
The first build takes about 15 minutes, nearly all of it ICU and PHP. Docker
keeps those in their own layer, so later builds only compile Cairo, until
`PHP_VERSION` or the script changes. Outside Docker, set `WORK` to a fixed
directory for the same effect.

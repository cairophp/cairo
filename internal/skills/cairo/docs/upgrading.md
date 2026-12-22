# Upgrading to 0.19

0.19 builds PHP extensions into an app's static binary: `cairo ext add`
pins an extension of PHP's own, a PECL package, a PIE package or a folder
of the app's in `cairo.lock`, and `cairo build` compiles what the lock
pins with the builder image ([Extensions](extensions.md),
[cairo CLI](cairo-cli.md)). `cairo serve` runs its code on huge pages, a
new world costs what its requests change, and the files and images of a
release carry GitHub's build provenance, which `install.sh` and the CLI
check ([Installation](install.md), [Docker](docker.md)). The binaries have
PHP 8.3.38, 8.4.29, 8.5.14 and 8.6.1, php.net's security releases, and the
release closes what a security review of Cairo found. Nothing changes in
most apps' code; what can be different once you run it is below. This
page lists, release by release, what to change when you upgrade; the
[CHANGELOG](https://github.com/cairophp/cairo/blob/main/CHANGELOG.md) has
every change.

First, the versions: the image tag `ghcr.io/cairophp/cairo:0.19`, the stubs
`cairophp/stubs:^0.19` ([Stability](stability.md) says why to pin the
minor version), and for an app with native functions or extensions of its
own the builder image `ghcr.io/cairophp/cairo-builder:0.19`, with which it
builds its binary again. The cairo CLI is 0.2. A Laravel app updates
`cairophp/laravel` to 0.5.1, an app on Octane `cairophp/laravel-octane` to
0.6.1, and a Symfony app `cairophp/symfony-runtime` to 0.3.1
(`composer update` takes them: the constraints stay `^0.5`, `^0.6` and
`^0.3`).

## From 0.18

Nothing to change for most apps. What is different once you run it:

- **The glibc binaries (`-gnu`) need glibc 2.38 or newer.** They are built
  on Debian 13 and run on Debian 13, Ubuntu 24.04, RHEL 10 and the
  distributions of their time, no longer on Debian 12: use the static
  binary or an image there. The static binaries and the images are as
  they were.
- **`cairo serve` copies its code onto huge pages as it starts.** Each
  server has the code in its own memory then (9 to 12 MB more RSS), for
  1.3 to 3.6% less CPU a request. `--huge-pages=false` or
  `CAIRO_HUGE_PAGES=off` leaves the code in its files, which a profiler
  such as `perf` needs to find its symbols. `opcache.huge_code_pages` is
  off whatever a php.ini says.
- **Flags are read on either side of the server file.**
  `cairo serve --threads 1 . --listen :8098` now listens on `:8098`; up to
  0.18 a flag after the file was dropped without a word when one stood
  before it. A second file is an error, and after `--` nothing is a flag.
- **The binary run as PHP reads only the `cairo.yml` that `CAIRO_CONFIG`
  names**, never the one in the current directory (the name `php` of the
  images, or PHP's own arguments). `cairo php` and `cairo admin` read the
  one in the current directory when the user or root owns it.
- **An `ini:` value of `cairo.yml` is one setting whatever its
  characters.** It is written as a quoted php.ini string; a number or a
  size, a boolean word and an expression of the `E_` constants stay bare.
- **The last error of a call is its request's own** in fiber and isolated
  mode and from one offload job to the next: `error_get_last()`,
  `json_last_error()`, `preg_last_error()`, libxml's, openssl's, intl's
  and the others ([Request-local statics](request-local.md)). A request, and
  an offload job, starts with none.
- **An offload job begins as a request does**: with the output buffers,
  the `RequestLocal` statics and the default locale that its thread had
  before its first job, and no seed of `mt_srand()`.
- **In isolated and classic mode a thread takes its next request once the
  request's PHP is over**, with what runs after the answer (deferred work,
  the code after `fastcgi_finish_request()`), not at the answer.
- **`Adapter::toSymfony()` sets `SERVER_PORT` to the port the server
  listens on**, never to the port of the client's Host.
- **A Rust route's body counts twice against `maxBodies()`** while its
  function runs, and a server with a Rust route does not start with a
  `maxBodies()` under twice `post_max_size`.
- **`Cairo\Native::call()` takes one or two arguments**: a third throws
  `ArgumentCountError`.
- **The static binaries have ICU 79.1** (from 74.2): a date, a number or a
  sort order of ext/intl can differ where Unicode's data changed.
- **A build with `PECL_EXTENSIONS` names each package's SHA-256**
  (`name-version=sha256`), and stops on a package with none.
- **`install.sh` and the CLI refuse a release after 0.18.0 that shows no
  attestation.** Every release from 0.19.0 has one.
  `CAIRO_REQUIRE_ATTESTATION=0` installs by `SHA256SUMS` alone.

An app with extensions that `Dockerfile.static` built in can move them to
`cairo.yml`'s `build:` and `cairo build`, which compiles the extensions
and links, where the Dockerfile builds PHP again
([Extensions](extensions.md)).

## From 0.17

0.18 brought the [cairo CLI](cairo-cli.md), [cairo.yml](configuration.md),
the [admin API](admin-api.md), [native routes](native-routes.md),
[time slices](time-slices.md) and Datadog's traces with nothing to set
([Datadog](datadog.md)). A Laravel app takes `cairophp/laravel` `^0.5`, an
app on Octane `cairophp/laravel-octane` `^0.6`, and a Symfony app
`cairophp/symfony-runtime` `^0.3`: each serves on the server of the app's
`cairo.yml` when it has one, and reads its native routes from
`routes/cairo.php` (Laravel) or `config/cairo.php` (Symfony).

Nothing to change for most apps. What is different once you run it:

- **In fiber mode, another request of the thread can run between two
  waits.** A request whose PHP code has computed for 5 ms gives way to the
  thread's other requests, also between two statements. Code that reads
  something the thread's requests share (a static, an object that outlives
  a request), computes and writes it back, and counted on no other request
  running in between, calls `Cairo\keepTurn()` first, keeps that state on
  the request instead, or turns the slices off with `$app->timeSlice(0)`,
  `--time-slice 0` or `CAIRO_TIME_SLICE=0`. What is one request's own
  (locals, `Context` values, a request-local static, a world's statics) is
  not touched. `cairophp/laravel` 0.5 keeps its turn where its pooled
  Predis connection needed it. Isolated and classic mode are as before.
- **`detectBlocking()` no longer reports a plain loop in PHP in fiber
  mode**, because it no longer holds its thread: `heavyRoutes()` names the
  route that computes.
- **The images run `cairo serve`, not `cairo serve server.php`.** The
  server is the `app.entry` of the app's `cairo.yml`, or `server.php` where
  there is none, as before ([Docker](docker.md)).
- **An app's library in Rust is built again.** The boundary to a Rust
  library is number 3: build it with the crate of `v0.18.0` (the builder
  image `0.18-php8.6-rust` does), or the binary stops at start.
- **Datadog's tracer needs no settings of yours in fiber and isolated
  mode.** Cairo opens the root span of each request and sets
  `datadog.trace.generate_root_span` and `datadog.trace.auto_flush_enabled`
  as a thread starts. A span that the app opened itself for each request,
  as 0.16.1 and 0.17 needed, has to go: it would sit below Cairo's
  ([Datadog](datadog.md)).

An app that adds a `cairo.yml` has its settings there and its routes in
`server.php`. A setting that both the file and `server.php` set stops the
server with both places named, and a file with no `php_ini` has PHP read
no php.ini at all: Cairo's defaults and the file's own settings
([cairo.yml](configuration.md)).

## From 0.16

Nothing to change. Three things are different once you run it:

- **A Symfony or Laravel request has the headers its client sent and no
  others.** The request a kernel gets (`$http->symfony()`,
  `Adapter::toSymfony()`, the Laravel and Symfony runtimes) was made with
  `Request::create()`, which gives a request a `User-Agent` (`Symfony`), an
  `Accept`, an `Accept-Language` and an `Accept-Charset` when its client
  sent none, and a `Content-Type` of a form to a POST without one. It is
  now made as `Request::createFromGlobals()` makes it, so those are absent
  when the client did not send them, and `getRequestUri()` is the client's
  own text, where it was built anew from the parsed query. Code that
  counted on a header being there asks with a default
  (`$request->headers->get('User-Agent', '')`)
  ([Frameworks](frameworks.md)).
- **`mysqli_get_client_stats()`, `mysqli_get_connection_stats()` and the
  mysqlnd section of `phpinfo()` report zeros.** `cairo serve` starts with
  `mysqlnd.collect_statistics` off. Queries and their results are as
  before. A monitoring tool that reads those counters gets them back with
  `mysqlnd.collect_statistics = 1` in the php.ini that Cairo loads
  ([mysqlnd's statistics are off](mysql.md#mysqlnds-statistics-are-off)).
- **curl no longer takes a certificate's common name for its host.** The
  static binaries and the image have curl 8.24.0. A server whose
  certificate has no subject alternative names, which browsers have
  refused for years, now fails `curl_exec()`'s check of the host: issue
  the certificate again with the name among its alternative names. The
  `-trixie` images have their distribution's curl, as before.

Huge pages need nothing: the server holds a few MiB more memory for them,
and `--huge-pages=false` or `CAIRO_HUGE_PAGES=off` turns them off
([Huge pages](docker.md#huge-pages)).

## 0.16.1

Nothing to change: the image tag `0.16` and the stubs `^0.16` brought it.
Three things are different since 0.16.1:

- **A tracing extension can run.** Cairo takes one of PHP's six reserved
  pointers, where it took five, so Datadog's tracer and its kind find one
  ([Datadog and other tracing extensions](datadog.md), which also says what
  to set so that each request is a trace of its own).
- **A loaded phpredis is listed, with a gate for each connection.** Tasks
  that share a `Redis` object each get their own replies, and fibers with a
  client each are inside the extension together as before
  ([phpredis on a client that tasks share](extension-levels.md#phpredis-on-a-client-that-tasks-share)).
  An app that listed it itself can drop the line;
  `$app->blocking(['redis'])` takes it off the list.
- **`'auto'` threads count a container's CPU limit.** A container limited
  to 2 CPUs of a 12-CPU host starts 2 request threads and 2 offload
  threads, where it started 12 and 12. An app that was sized by the
  machine's CPUs inside such a container names its number
  (`$app->threads(n)`, `--threads N`); with `GOMAXPROCS` set, `'auto'`
  counts the machine's CPUs as before
  ([Docker](docker.md)).

A Laravel app on Laravel 11 or 12 takes `cairophp/laravel` 0.3.1, which
boots there with the connection pools on.

## From 0.15

Nothing to change for 0.16, which changed what a server does with more
requests than it can run ([Overload](overload.md)), and was built with Go
1.27.5 and the newest versions of its dependencies, which six security
advisories named. A Laravel app took `cairophp/laravel` `^0.3` and, through
Octane, `cairophp/laravel-octane` `^0.5` for the settings of
[Overload](overload.md#laravel). Two things are different since 0.16:

- **Requests that wait are not always served in the order they came.**
  Requests wait for a PHP thread in isolated and classic mode, and for a
  place of `maxInFlight()` in fiber mode. They are handed out oldest first
  until the oldest has waited 0.1 s, so a server that keeps up serves in
  order as before, and newest first from then on.
  `$app->newestFirstAfter(0)` keeps the order of arrival always
  ([The newest first, once the oldest is old](overload.md#the-newest-first-once-the-oldest-is-old)).
- **In fiber mode a request whose client left while it waited is never
  begun.** Before, it began once its thread was free and ended at its
  first wait with `Cairo\Context\Canceled`, or ran to its end when it
  never waited. Isolated and classic mode dropped such a request already
  ([A client that leaves](overload.md#a-client-that-leaves)).

New, and off until you set it: `$app->maxQueueWait(seconds)` answers a
request that has waited that long with a 503 and `Retry-After`, a gRPC call
with UNAVAILABLE
([A longest wait, and a 503](overload.md#a-longest-wait-and-a-503)).

## 0.15.1 to 0.15.4

Nothing to change: the image tag `0.15` and the stubs `^0.15` brought
0.15.4, which serves faster with nothing to set: answers of 2 KiB and more
leave with no copy in Go, a body sent without its length starts with a
buffer of 8 KiB, and a server whose threads are all full spends far less
CPU on the requests that wait. One thing is different once you run it:

- A PHP thread keeps as many idle fibers as its load used, up to 1,024
  (it kept 64), and gives them back in the seconds after the load ends,
  down to 8. For a few seconds after a burst of requests that wait, the
  process holds more memory: an idle fiber keeps the stack pages its last
  request touched.

0.15.3 changed two things:

- An [offload thread](offload-work.md) runs `server.php` when its first job
  comes, not when the server starts, so an app that never calls `offload()`
  boots once for each request thread and no more. Name a number of offload
  threads (`$app->offloadThreads(n)`, `--offload-threads N`) to have them
  boot at the start as before.
- A request that waits for a connection of a [pool](pools.md) stops waiting
  when it ends, at its deadline or when it is cancelled. Before, it waited
  until a connection came back, also after its client had the 504.

0.15.2 added [`cairo skills publish`](command-line.md#cairo-skills-publish),
which writes skills for coding agents into your app; run it again after each
upgrade, so they describe the release you serve.

## From 0.14

An app with no native functions had nothing to change for 0.15.

An app with native functions builds its binary again with the builder, and
has two things to check since 0.15:

- **The namespace `Native\` is for native functions.** The binary makes a
  PHP function of each function you registered, when it starts:
  `user_profile.get` is `Native\UserProfile\get()`. A function of your own
  with the same name in that namespace would be declared twice, which PHP
  refuses.
- **Two names that PHP takes for one stop the binary at start.** PHP does
  not tell `user_profile.get` from `userprofile.get`: the binary names both
  and does not start. Rename one.

`Cairo\Native::call()` works as before, and the two ways of calling answer
alike ([Calling a function](native-functions.md#calling-a-function)).

## From 0.13

Nothing to change for 0.14, which added
[native functions](native-functions.md): Go code of your app, compiled into
the binary, that PHP calls by name, and PHP handlers that your Go code
calls by name. An app with Go code of its own builds its binary with the
builder
([Building a binary with your functions](native-functions.md#building-a-binary-with-your-functions))
and runs it in place of the released one.

## 0.13.4

Nothing to change. In 0.13.4 the static binary on musl for x86-64 (the
default download and the Alpine image) copies memory with a routine of its
own in place of musl's plain loop. Measured against 0.13.3 on a Symfony
and a Laravel app under load: 2 to 6% more requests a second on a page
that mixes queries, HTTP calls and hashing, 4 to 6% on a route that only
hashes, and no change on a hello page or a page of queries; memory moved
by no more than runs of one binary differ by. It still starts on any
x86-64 CPU. The glibc binaries (`-gnu`), the `-trixie` images and arm64
are as before.

## 0.13.3

Nothing to change. 0.13.3 fixes `cairo php` for a script that looks for a
class in the `Cairo` namespace which does not exist: it ended with a fatal
error (`Failed opening required '.../loader.php'`). Symfony does that for
each bundle, so `bin/console` and the scripts Composer runs failed under
`cairo php` in an app with the bundle of cairophp/symfony-runtime 0.2.0
(0.2.1 of that package avoids it on an older Cairo as well). A server was
never affected.

## 0.13.2

One thing to check, in fiber mode only. PHP's default locale
(`Locale::setDefault()`) is now each request's own
([the default locale](request-local.md#the-default-locale)): a request
starts with the locale its thread had when it began to serve, and what it
sets ends with it. Before, a request went on with the locale of whichever
request had run last on its thread. An app that set the locale once, in the
first request of a thread and for all that follow, sets it while it boots
instead (in `server.php`, or where the app is made).

The static binary on musl, which is the default download and the Alpine
image, now runs PHP's code for the CPU it is on (the SHA extensions, SSSE3,
AVX2), as the glibc binaries always did: a SHA-256 of 50 MiB went from
144 ms to about 32 ms. Nothing to change for it.

## 0.13.1

Nothing to change. 0.13.1 makes the calls that every request makes of the
engine cheaper (a channel, a context, a task, a call into Go) and nothing
behaves differently, so the image tag `0.13` and the stubs `^0.13` pick it
up as they are. Measured on one machine, PHP 8.6: a round trip between two
fibers over two channels 1,826 ns to 1,022 ns, `Context::current()` 13 ns
to 6 ns, `async()` with `await()` 747 ns to 645 ns, and a call into Go that
a fiber makes alone 51 µs to 1.9 µs.

## From 0.12

0.13 makes the C extensions that were measured to hold a PHP thread
non-blocking with no line in `server.php`: memcached, mongodb, amqp, ldap,
the ODBC and SQL Server drivers and more are listed once they are loaded
([Extensions and other waits without a hook](nonblocking.md)). For an app
that loads one of them and never listed it, a few behaviours change.

Nothing changes for an app that loads none of the extensions in
[the list](nonblocking.md#extensions-that-are-listed-once-they-are-loaded),
or that already lists the ones it loads with `nonBlocking()`: an entry of
the app's keeps its level.

| What changed | What to do |
|---|---|
| A loaded extension of the list is non-blocking without `nonBlocking()`: while one request waits inside it, other requests run on the thread, where the wait held the thread before. One call is still whole: fibers take turns in the extension, or on each connection | Nothing, for an app whose requests each have a connection of their own. `->blocking(['memcached'])` keeps an extension as it was, and `->hooks(Hook::ALL & ~Hook::LOADED)` all of them ([Turning it off](nonblocking.md#turning-it-off)) |
| On a connection that requests share (a client kept in a static), the calls of two requests can alternate | Give a sequence that must not be interrupted (a transaction) a connection of its own, from a [`Cairo\Pool`](pools.md) |
| A request's deadline ends a wait inside such an extension and cuts that connection, as it does for PDO | Reconnect after a call that failed at a deadline, or take connections from a pool, which drops the one that was cut |
| `Hook::LOADED` is the list as a whole, and it is in `Hook::ALL` | An app that passes its own flags to `hooks()` adds `Hook::LOADED` (with `Hook::EXTENSIONS`) to get the list |
| The handler of `AMQPQueue::consume()` or `GearmanWorker::work()`, or a user function of SQLite, in an extension that takes turns no longer waits for its own return when it awaits a task that calls the extension | Nothing |

New and optional: `nonBlocking([...], perConnection: true)` is a level
between taking turns and `concurrent: true`
([A gate for each connection](nonblocking.md#a-gate-for-each-connection)),
for an extension of your own list whose requests each have a connection.

## From 0.11

0.12 ran a framework's booted app in fiber mode (`Cairo\World`), compressed
answers (`$http->compress()`), and ended a PDO transaction with the request
that began it.

| What changed | What to do |
|---|---|
| A PDO transaction that a request leaves open is rolled back when the request ends, and the log says so (fiber and isolated mode). An `offload()` job's ends with the job | Commit in the request that began it. A transaction that must outlive its request belongs to a task under `Context::withoutCancel()` ([Runtime hooks](runtime-hooks.md)) |
| A PDO made with `PDO::ATTR_PERSISTENT` while another PDO holds the same persistent connection gets a connection of its own, which closes with it | Nothing, unless your code counted on two PDOs sharing one connection: share the PDO, or use a [`Cairo\Pool`](pools.md) |
| A trace that a request brings (`traceparent`) is continued, but its caller no longer decides whether it is recorded: `tracing(sample: ...)` draws for it here | Behind callers you trust (a mesh), set `OTEL_TRACES_SAMPLER` (for example `parentbased_traceidratio`) and no `sample` |
| A client's `Baggage` header is not taken in, so it is not handed on to the services that `Cairo\Grpc\Client` calls | Pass what the next service needs in metadata of your own |
| The redirect from HTTP to HTTPS (`redirectHttp`) answers `421 Misdirected Request` for a host that the server has no certificate for | Add the name to the certificate or to `autoTls()` |

## From 0.10 or older

0.11 was a security release: the fixes from a review of 0.10, in every mode.
Requests reach PHP by PHP's own rules and within `php.ini`'s limits, and
nothing one request leaves on its thread reaches the next. What changed
there, by what your app does:

### Request bodies and uploads

| What changed | What to do |
|---|---|
| Bodies and uploads follow `php.ini`: PHP's defaults are 8 MiB a body (`post_max_size`) and 2 MiB a file (`upload_max_filesize`). Cairo allowed 32 MiB before | Raise them in a `php.ini` of your own (`cairo serve --php-ini php.ini`) for forms that take more |
| `$http->maxBodies()` bounds the bytes of bodies a server holds at once, 256 MiB by default; past it a request gets 503 | Set it to what the machine can spare ([HTTP server](http-server.md)) |
| A body has 60 seconds to arrive on a server with no read timeout | Set `timeouts(read: ...)` to the longest upload you accept |

### Paths, headers and cookies

| What changed | What to do |
|---|---|
| `$_SERVER['REQUEST_URI']` is no longer decoded, as under PHP-FPM | Compare decoded paths with `$req->path()` or `PATH_INFO`, or `rawurldecode()` it |
| A one-part route parameter no longer takes a `/` through `%2F`: such a path is a 404 | Declare the parameter as the rest of the path: `{name...}` |
| A header whose name has `_` or another character that is no letter, digit or `-` no longer reaches PHP | Send `X-Token`, not `X_Token` |
| A cookie's name is not URL-decoded, and a `+` in its value stays a plus sign, as under PHP-FPM | Nothing, unless your code relied on the old decoding |

### Sessions and limits

| What changed | What to do |
|---|---|
| In isolated mode a session ends with its request, as under PHP-FPM | Call `session_start()` in each request that uses one, or set `session.auto_start` |
| `session_start()` throws in fiber mode | Serve an app with sessions in isolated mode ([Which mode does my app need?](choose-a-mode.md)) |
| `set_time_limit()` and `max_execution_time` no longer change anything in fiber and isolated mode | Use `Middleware::timeout()` |
| A thread past `maxRequests()` or `maxMemory()` serves on while as many threads as the pool has are still finishing their requests | Nothing: it is replaced once one of them has ended |

### Deadlines and connections

| What changed | What to do |
|---|---|
| A stream, an ext-sockets socket or a `Cairo\Net` connection whose read or write ended at the request's deadline (or a `withTimeout()`) is closed | Open a new one after catching the exception, or use the connection's own timeout (`stream_set_timeout()`, `setTimeout()`) |
| Code that never waits is stopped at its deadline also when the client has left, and in a fiber the app made itself (`new Fiber`), where `sleep()` and socket reads now throw `Context\DeadlineExceeded` | Nothing, unless code caught nothing there |
| A pool's connection that `get()` gave under `Context::run()` stays the fiber's after `run()` returns; after such a context ended, the fiber's next `get()` gives a new connection | Nothing, in most apps |
| A pool's `$reset` no longer sees an open transaction: it is rolled back first | Remove your own rollback from `$reset` if you like |
| `Cairo\Net` reads of more than 16 MiB are made in pieces | Read in a loop until you have what you need |

### TLS of PHP's client streams

| What changed | What to do |
|---|---|
| A stream with `verify_peer` off still verifies the server's name, as under PHP | Turn `verify_peer_name` off as well where that is meant (tests only) |
| A context with an `ssl` option that Cairo's TLS cannot follow no longer connects, and the error names the option | Drop the option, or open an issue for the one you need ([TLS for outgoing connections](tls.md)) |

### gRPC and WebSockets

| What changed | What to do |
|---|---|
| A gRPC server answers reflection (grpcurl, Postman) only when declared | Add `$grpc->reflection()` where the API is not public |
| A status from `Cairo\Grpc\Client` that a handler lets through is no longer passed to its caller: it is logged and the call ends with `INTERNAL` | In a gateway, catch `Cairo\Grpc\ClientException` and throw a `Cairo\Grpc\Exception` with the code and text the caller may read |
| `cairo gen` refuses an `option php_namespace` that is no PHP namespace | Fix the option in the `.proto` file |
| A WebSocket handler that asks for messages of more than 1 GiB (`maxMessage:`) throws | Ask for less |

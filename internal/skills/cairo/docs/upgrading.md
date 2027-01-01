# Upgrading to 0.21

0.21 has one command for everything, `cairo run`, and servers that a PHP file
makes and serves itself, as in Go: no `Cairo\App`, no `return $app`. Tasks are
started with [`go()`](concurrency.md), with locks, groups and
[`defer()`](concurrency.md#defer) as Go has them, and a name makes a channel,
a map or a lock [the same for every
thread](concurrency.md#shared-by-every-thread).

**Nothing has to change on the day you upgrade.** `cairo serve`, `cairo php`
and every `server.php` that returns a `Cairo\App` work as before. `Cairo\App`
goes in 1.0, and these pages no longer describe it, so move when it suits
you: [below](#from-cairoapp-to-servers-of-your-own) is how. This page lists,
release by release, what to change when you upgrade; the
[CHANGELOG](https://github.com/cairophp/cairo/blob/main/CHANGELOG.md) has
every change.

First, the versions: the image tag `ghcr.io/cairophp/cairo:0.21`, the stubs
`cairophp/stubs:^0.21` ([Stability](stability.md) says why to pin the minor
version), and for an app with native functions or extensions of its own the
builder image `ghcr.io/cairophp/cairo-builder:0.21`, with which it builds its
binary again. `cairo run` in the cairo CLI needs its newest release
(`cairo upgrade --cli`), and a Symfony app served with `cairo run` the newest
`cairophp/symfony-runtime`.

## 0.21.2

Nothing to change: the image tag `0.21` and the stubs `^0.21` bring it.
Upgrade soon if you run PHP 8.5 or 8.6, or a `-trixie` image of any PHP: a
fault in PHP's own JIT could crash a server where often-run code calls a
static method on an object (`$this->method()`). Cairo's builds of PHP now
repair it. If you turned the JIT off for it (`opcache.jit=off`), you can turn
it on again. A PHP that you built yourself needs `scripts/patch-php.sh` on
its source.

## 0.21.1

Nothing to change: the image tag `0.21` and the stubs `^0.21` bring it. In
fiber mode, the error handlers that a request sets are its own however many
it has set, also while it waits. In 0.21.0 that held for the first eight,
and with more of them another request's error could reach them.

## From 0.20

What can be different once you run it:

- **`memory_limit` is each request's own in fiber mode.** A request that
  passes it gets a 500 alone, where it ended its thread with every request on
  it. A `memory_limit` that was raised to have room for many requests at a
  time can go back to what one page needs, and `ini_set('memory_limit')` in a
  request is over with that request ([Memory](supervision.md#memory)).
- **Requests wait when the server's memory is almost full**, in fiber mode:
  once the PHP threads have three quarters of the container's memory. Look
  for `requests wait for memory` in the log; `max_total_memory: 0` in
  `cairo.yml` turns it off
  ([When memory is almost full](overload.md#when-memory-is-almost-full)).
- **A cached route names the headers that its answer varies on.** An answer
  whose `Vary` has a request header that `cache(vary: [...])` does not list
  is no longer kept: a log line names the route and the header to add. Look
  for "a cached route's answer is not kept" after the upgrade, or PHP runs
  for each of those requests ([Response cache](response-cache.md)).
- **The servers of one app stop at once.** A request in flight that calls
  another server of its own app over the network is refused once the stop
  has begun ([Stopping the server](supervision.md#stopping-the-server)).
- **The Mercure hub is no longer part of Cairo.** `$http->mercure()`, the
  class `Cairo\Http\Mercure` and `mercure_publish()` are gone, and so are
  the build tag `nomercure`, the build argument `CAIRO_TAGS` and the option
  `--mercure` of the builder. A `server.php` that calls `$http->mercure()`
  fails at start. For live updates from Go, with no fiber held, use
  [topics](live-updates.md#3-one-message-to-every-listener-topics),
  over Server-Sent Events or WebSockets. An app that needs the Mercure
  protocol runs a hub as a server of its own and publishes to it over HTTP.
- **Run `cairo gen` again** when a `.proto` file of yours has an enum with
  `allow_alias`, a `double` that can be `NAN` or `INF`, or a method whose
  request or reply is a `google.protobuf` type such as `StringValue` or
  `Timestamp`. Such a method is now `mixed` in the generated interface, where
  it said `array` and could not be implemented
  ([gRPC](grpc.md#methods-with-googleprotobuf-messages)).
- **A gRPC service needs only its class**: `$grpc->service(Orders::class)`,
  with no `proto()` and no service name
  ([gRPC](grpc.md#register-a-service)). The form with both works as before,
  also with the generated code you have. For the new one, and for one class
  that serves two services with streaming methods, run `cairo gen` again.
  Generate and serve with the same version: a server of 0.20.0 gives the
  streaming methods of newly generated code arrays instead of messages.
- **A task's failure ends its request.** That is for `go()` alone: an
  exception that leaves such a task is logged and the request's next wait
  throws ([When a task fails](concurrency.md#when-a-task-fails)). `async()`,
  `await()` and `all()` are as they were.
- **A request whose tasks all wait for one another fails** with
  `Cairo\Context\Deadlock` after a second or two, where it hung until its
  deadline ([When tasks wait for one
  another](concurrency.md#when-tasks-wait-for-one-another)).
- **A request that waits for an SQLite lock no longer holds its thread**,
  with no line of yours. Other requests of the thread run meanwhile, so on a
  connection that requests share, such as one in a static, their calls can
  now alternate. Give each request a connection of its own (a
  [pool](pools.md)), or have it as it was with
  `blocking(['pdo:sqlite', 'sqlite3'])`
  ([Non-blocking extensions](nonblocking.md#extensions-that-are-listed-once-they-are-loaded)).
- **`$_GET`, `echo`, `header()` and `exit()` work in fiber mode**, each
  request with its own ([Concurrency modes](modes.md#_get-echo-and-exit-in-fiber-mode)).
  Look at these where your code counted on the old behaviour:
  - In fiber mode a handler that returns nothing answers with what it
    echoed. Before, the answer was `null` and the text went to the server's
    output. Write notes for yourself with `error_log()`, not `echo`.
  - `exit()` in a handler ends its request, in every mode, and what was
    echoed is the answer. Before, the client got a 500 and the thread
    started anew.
  - `header()`, `setcookie()` and `http_response_code()` beside an answer
    that the handler returns are sent with it, in every mode. A `Response`
    keeps its own status and its own headers. Take out a call that had no
    effect until now.
  - In fiber mode `$_SERVER` has the request's keys over the thread's, and
    what a request writes there is gone when it ends. Set what every request
    needs in your file, before `serve()`.
  - `php://input` of an isolated request has the body of a form too, as
    under PHP-FPM.

## From `Cairo\App` to servers of your own

```php
<?php // server.php, before
use Cairo\App;
use Cairo\Http\Response;

$app = new App();
$app->threads(8);
$app->http(':8080')
    ->get('/', fn () => Response::text('hello'))
    ->compress();
$app->grpc(':9000')
    ->proto(__DIR__ . '/orders.proto')
    ->service('shop.Orders', Orders::class);

return $app;
```

```php
<?php // server.php, after
use Cairo\Config;
use Cairo\Grpc;
use Cairo\Http;
use Cairo\Http\Response;
use function Cairo\go;

Config::threads(8);

$http = new Http\Server(':8080');
$http->get('/', fn () => Response::text('hello'))
     ->compress();

$grpc = new Grpc\Server(':9000');
$grpc->service(Orders::class);

go(fn () => $grpc->serve());
$http->serve();
```

```sh
cairo run server.php        # was: cairo serve server.php
```

| Before | After |
|---|---|
| `new App()`, `return $app` | Nothing: the file is a program |
| `$app->http(':8080')` | `new Cairo\Http\Server(':8080')`, and `serve()` at the end |
| `$app->grpc(':9000')` | `new Cairo\Grpc\Server(':9000')`, and `serve()` |
| `$app->threads(8)`, and every other setting of the app | `Config::threads(8)`: the same names on `Cairo\Config`, or [cairo.yml](configuration.md) |
| `$app->handle('name', $fn)` | `Cairo\handle('name', $fn)` |
| `cairo serve server.php` | `cairo run server.php` |
| `cairo serve public/` | `cairo run public/` |
| `cairo php job.php`, `cairo php artisan migrate` | `cairo run job.php`, `cairo run artisan migrate` |
| `cairo serve server.php --threads 8` | `cairo run --threads 8 server.php`: options stand before the file |

Three things to know as you move:

- **The file runs once.** `server.php` used to run on every PHP thread. Now
  each thread gets a copy of your handlers and of the variables they use, so
  what cannot be copied (an open connection, a file) is an error at start that
  names it. Open such things in the handler, or in a [pool](pools.md) ([What
  handlers share with the
  program](programs.md#what-handlers-share-with-the-program)).
- **A reload starts the program anew** in the same process: its first lines
  have to run again. It answers the requests in flight first and refuses new
  connections until it listens again ([Reloading the code](reload.md)).
- **`cairo run` serves a file that still returns an `App`** as `cairo serve`
  does, so the command can change before the file does.

## From 0.19

0.20 is about what a request costs, and nothing changes in most apps' code.
What is different once you run it:

- **The JIT's default on PHP 8.4 and newer is `opcache.jit = 1054`**, where
  it was `tracing`: the tracing JIT without the local variables it kept in
  CPU registers. PHP 8.4 to 8.6 have a bug there
  ([php-src#24445](https://github.com/php/php-src/issues/24445)): a `catch`
  could read an old value of a local variable after a function of PHP's own
  threw in the same function. The pages that were measured cost the same.
  A `php.ini` that sets `opcache.jit` itself keeps its value, and with
  `tracing` the bug ([Building](building.md)).
- **`cairo serve` runs its threads under Linux's batch policy**
  (`SCHED_BATCH`, which needs no privilege), so the server's threads that
  wake no longer push PHP off its CPU. What Go answers alone while every
  CPU runs PHP (a file, a cached answer, a native route) can wait a few
  milliseconds more for its turn. A policy the server was started with
  (`chrt`, a systemd unit's `CPUSchedulingPolicy`) is left as it is, a
  kernel or a sandbox that refuses has the server say so and run as
  before, and a program the app starts inherits the policy
  (`chrt -o 0 program` starts one under the normal one).
  `--sched-batch=false` or `CAIRO_SCHED_BATCH=off` turns it off
  ([The batch policy](docker.md#the-batch-policy)).
- **The static musl binary allocates with mimalloc** (hardened), in the
  place of musl's allocator: a few MB more memory a server, more with more
  PHP threads, for less CPU a request
  ([One static binary](building.md#one-static-binary)). The glibc binary
  keeps glibc's allocator.
- **A release's PHP is compiled with a profile** of what requests run.
  `cairo version` has a second line, `PHP profile:`; its first line is the
  version as before, so a script that reads the version reads the first
  line. A binary of `make static` has no profile unless the build names one
  ([Building](building.md)).
- **The parameter of `maxInFlight()` is named `requests`**:
  `maxInFlight(requests: 500)`, as the new `maxRunning(threads: 4)` (in
  `cairo.yml`, `limits.max_running`). A call that named it `n:` names it
  `requests:` now; a call by position is as it was.
- **A `Cairo\Channel` can no longer be cloned or serialized.** A copy
  shared nothing with the fibers that waited on the original. Its API is
  otherwise as it was, in C now.
- **A fiber gives way where a function of PHP's own returns** (PHP 8.4 and
  newer, with time slices on), so a request in a loop that the JIT
  compiled in pieces no longer keeps its thread until the loop is done.
- **`DateTime::getLastErrors()`** (and `date_get_last_errors()`) is each
  request's own in fiber and isolated mode, as the last error of PHP's
  other calls is since 0.19.
- **The cycles a request that failed left are collected as cleanup**, with
  five seconds of their own (`withoutCancel()`): what that throws is
  logged, and no longer ends the PHP thread and the other requests it held.
- **A Rust library built on this release's crate** no longer ends a
  server with about 38 PHP threads or more as it starts (`out of TLS
  keys`): build such a library again on the crate of `v0.20.0`
  ([Native functions in Rust](native-functions-rust.md)).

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
| `session_start()` throws in fiber mode (it works there again, for each request, from 0.21) | Serve an app with sessions in isolated mode ([Which mode does my app need?](choose-a-mode.md)) |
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

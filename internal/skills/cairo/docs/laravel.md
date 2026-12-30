# A Laravel app on Cairo, through Octane

Laravel runs on Cairo through [Laravel Octane](https://laravel.com/docs/octane)
and the `cairophp/laravel-octane` driver, like it runs on Swoole or
RoadRunner: your app boots once per thread and serves many requests. You
will serve a new Laravel app, make a page call two services at once with
`Octane::concurrently()`, try fiber mode, serve the app without Octane, and
run the queue worker and the scheduler on the same binary.

**You need:** Cairo ([Your first app](first-app.md) installs it) and
Composer. The binary is PHP's command line too, with the `pcntl` extension
that Octane's commands need, so no other PHP is needed.

## 1. A new app with Octane

```sh
composer create-project laravel/laravel shop
cd shop
composer require laravel/octane cairophp/laravel-octane
```

Octane starts the server with the `cairo` binary it finds on your `PATH`
(the install script put it there) or in the project's root;
`--binary=/path/to/cairo` names another.

## 2. Serve it

```sh
cairo run artisan octane:start --server=cairo
```

```
   INFO  Server running on http://127.0.0.1:8000 (isolated mode).

level=INFO msg="http server listening" addr=127.0.0.1:8000 routes=1 tls=false
```

`http://127.0.0.1:8000/` is Laravel's welcome page. Set
`OCTANE_SERVER=cairo` in `.env` and `octane:start` needs no `--server`.
What runs:

- Each PHP thread boots your app once and serves one request at a time;
  between two requests Octane's listeners flush the state a request left
  (the auth guard, the request, the session). This is **isolated mode**,
  the same model as every Octane server.
- Files under `public/` are sent by Go, and every other path goes to
  Laravel.
- `--workers` is the number of threads (one per core by default), and
  `--max-requests` (500 by default) how many requests a booted app serves
  before its thread is replaced by a fresh one.

`php artisan` commands run the same way with the binary:
`cairo run artisan migrate`, `cairo run artisan tinker`.

## 3. Two calls at once

A page that asks two services one after the other waits for the sum of
both. `Octane::concurrently()` runs its closures at the same time, each in
a fiber of the request on Cairo, so their waits overlap:

```php
<?php // routes/web.php
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Route;
use Laravel\Octane\Facades\Octane;

Route::get('/slow', function () {
    usleep(300_000);                          // stands in for a slow service
    return ['ok' => true];
});

Route::get('/dashboard', function () {
    $start = microtime(true);
    [$a, $b] = Octane::concurrently([
        fn () => Http::get(url('/slow'))->json(),
        fn () => Http::get(url('/slow'))->json(),
    ]);
    return ['a' => $a, 'b' => $b, 'took_ms' => (int) ((microtime(true) - $start) * 1000)];
});
```

```sh
cairo run artisan octane:start --server=cairo --workers=4
curl 127.0.0.1:8000/dashboard        # "took_ms": about 300, not 600
```

On RoadRunner `concurrently()` runs the closures one after
another; on Swoole each is serialized and sent to a task worker. On Cairo
they run inside the request, as fibers of it, with the request's own app
and container, so a closure may use anything the request can.
`Cairo\go()`, `Cairo\async()` and `await()` work inside a request as well.

Each task has a database connection of its own, and its transactions to
itself: it is not inside a transaction that the request has open.
(cairophp/laravel up to 0.5.1 counted the transactions of `go()` and
`async()` tasks together, and rows written by several tasks at once could be
lost: update the package if your tasks write in transactions.)

## 4. Fiber mode

In isolated mode a thread that waits on a slow query does nothing else
meanwhile. In **fiber mode** each thread runs several requests at once
(`--concurrency`, 8 by default), and while one waits the others run. A
thread still boots your app once. Each request runs in a world of its own on
that app: it starts with the app as boot left it, as under PHP-FPM, and what
it did to the app is gone when it ends, so there is nothing to reset between
two requests. Octane's `octane:start` has no option for it, so the driver's
own command starts the server:

```sh
cairo run artisan octane:cairo --mode=fibers --workers=4 --concurrency=16
```

With one thread (`--workers=1`), 16 requests to `/slow` at once take half
a second instead of five.

It pays off when requests mostly wait: on a page with two queries and two
200 ms calls to another service, 4 threads of 16 served 151 requests a
second where 40 isolated workers served 95, in 168 MB instead of 267 MB.
When requests mostly compute, it gains nothing. A request takes its database
connection from a pool of its thread, so `--workers` times `--concurrency`
connections are the most the server opens to your database.

What differs from isolated mode:

- A request may take `max_execution_time` of `config/octane.php` (30
  seconds). Past them its client gets a `504` and that request is stopped,
  and the requests beside it go on.
- What PHP has once for a thread is shared by its requests: a function's
  `static` variable, a global variable, the time zone, an `ini_set()`. Run
  your test suite against the server with `--detect-leaks` on first: it logs
  what a request left for the others.
- Code that includes a file inside a request and remembers that in a static
  property includes it again in the next request, whose world starts
  without that memory: guard such a file with `require_once` or
  `function_exists()`.
- Output a request `echo`es instead of returning a response goes to the
  server's output, not to its client. `dd()` shows its page in the browser
  (from 0.21).
- `$_SERVER`, `$_GET` and the other superglobals are the request's own (from
  0.21). With 0.20.0 and older, read the request through `request()`.
- Laravel's `file` session driver cleans old sessions inside a request now
  and then (`lottery` in `config/session.php`, 2 requests in 100): it walks
  the whole sessions folder. With a very large folder that is one long
  stretch of PHP, which holds its thread, and the [blocking
  detector](blocking.md) names it (`FileSessionHandler->gc()`). Keep
  sessions in Redis, where they expire by themselves, or in the database,
  where the cleanup is one query, or set the lottery to `[0, 100]` and run
  `php artisan session:garbage-collect` (Laravel 13) on a schedule.

This is the driver from 0.4 on, with Cairo 0.12.1. Fiber mode is served by
[cairophp/laravel](https://github.com/cairophp/laravel), which the driver
installs; the driver's [README](https://github.com/cairophp/octane) has the
measurements and how to choose `--concurrency`.

## 5. Without Octane

An app that uses nothing of Octane's own API can leave Octane out.
`cairophp/laravel` alone serves it the way fiber mode does, with a
`server.php` that is yours to add routes and servers to:

```sh
composer require cairophp/laravel
cairo run artisan cairo:install     # writes server.php and config/cairo.php
cairo run artisan cairo:serve
```

```
   INFO  Server running on http://127.0.0.1:8000 (one app for each thread, a new world for each request).
```

`cairo:serve` takes `--threads`, `--in-flight` (the requests a thread runs
at once), `--timeout`, `--watch` and more; `cairo:reload`, `cairo:stop` and
`cairo:status` go with it. A container can run `cairo run server.php`
itself, with no artisan in between. Packages that follow requests by
Octane's events (Laravel Telescope, for one) keep working: the runtime fires
them. Its [README](https://github.com/cairophp/laravel) has the settings,
the connection pools and what stays shared between requests.

On MySQL or MariaDB, two lines in `config/database.php` halve the round trips
of every query, in each of the ways above:
[One round trip a statement in Laravel](mysql.md#one-round-trip-a-statement-in-laravel).

## 6. Reload, queues and the scheduler

```sh
cairo run artisan octane:start --server=cairo --watch     # development: reload on change
cairo run artisan octane:reload --server=cairo            # after a deploy
```

Cairo watches the files itself (no Node, no chokidar), and replaces each
thread with one that has booted the app anew; no request fails. A changed
`.env` restarts the server in place with `--watch`; after a deploy that
changes `.env`, restart it.

Queue workers and the scheduler are commands:

```sh
cairo run artisan queue:work
cairo run artisan schedule:work
```

They stop cleanly on `SIGTERM`, finishing the job in hand. In Docker, the
official image runs the same app as a server or a worker by its command;
see [Docker: Laravel in the image](docker.md#laravel-in-the-image).

## What is not there yet

- HTTPS in the Octane server: end TLS in a proxy in front of it, or serve
  the app from a `server.php` of your own with `$http->fallback($kernel)`
  and TLS there ([Frameworks](frameworks.md)).

## Where to go next

- Ship it: [Docker](docker.md#laravel-in-the-image), [Ship it](production.md).
- The details: [cairophp/octane](https://github.com/cairophp/octane),
  [cairophp/laravel](https://github.com/cairophp/laravel),
  [Frameworks](frameworks.md), [Isolated mode](isolated-mode.md),
  [Request-local statics](request-local.md#laravel).
- Working with a coding agent: `cairo skills publish --laravel` gives it
  what it needs to know about Cairo and the Laravel packages
  ([Command line](command-line.md#cairo-skills-publish)).

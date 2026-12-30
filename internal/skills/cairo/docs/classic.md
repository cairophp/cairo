# Classic mode: WordPress and other script apps

Apps that are a set of PHP scripts (WordPress, Drupal, phpMyAdmin, a folder of
`.php` files) expect what PHP-FPM gives them: a fresh PHP request for every
HTTP request, in which they load their files, define their functions and
constants and keep their state in globals. Classic mode gives them that. Name
the folder, and there is nothing to write:

```sh
cairo run wordpress/
```

A [program](programs.md) serves the same scripts when the server needs
settings of its own:

```php
<?php // server.php

use Cairo\Config;
use Cairo\Http\Server;

Config::concurrency('classic');
Config::threads(8);

$http = new Server(':8080');
$http->scripts(__DIR__ . '/wordpress');
$http->serve();
```

```sh
cairo run server.php
```

`scripts($dir)` does what nginx's `try_files` and `fastcgi_split_path_info`
do in front of PHP-FPM:

| Request | What answers it |
|---|---|
| `/wp-login.php` | the script `wp-login.php` |
| `/index.php/some/path` | `index.php`, with `PATH_INFO` = `/some/path` |
| `/wp-admin/` | `wp-admin/index.php` |
| `/wp-admin` | a 301 to `/wp-admin/`, on the same host whatever the path spelled before it |
| `/wp-content/themes/x/style.css` | the file, served by Go (as `publicDir()`) |
| `/2026/11/hello-world/`, any other path | the front controller `index.php` (WordPress' pretty links) |
| `/.env`, `/.git/config`, any hidden path | the front controller: hidden files are never served |
| `/wp-config.php.bak`, `/old.php5`, `/lib.inc` | the front controller: what holds PHP code is never served as a file (the [rule](frameworks.md) of `publicDir()`) |

Without an `index.php` at the root, a path that names no script and no file
is a 404. A PHP file is never sent as a file, and every lookup stays inside
the directory, symlinks included. `$_SERVER['REQUEST_URI']` is the path as
the client wrote it, and `SCRIPT_NAME`, `PATH_INFO` and `PHP_SELF` are
decoded, as under PHP-FPM; a path with a control character in it (`%00`,
`%0A`) is answered with 400.

## Every request is PHP's own

When every route of the server is `scripts()`, as above, each request runs
only its script, as under PHP-FPM, and every request behaves the same. Cairo
sets PHP's request information and PHP itself reads the cookies, parses the
forms and the uploads, and runs the script, with no Cairo PHP code around it.
server.php runs once, on a thread of its own, and never before a request: what
it sets in PHP (`ini_set()`, a constant, a function, a file it requires) does
not reach the scripts. A setting that every script needs goes in php.ini, or
in a file that php.ini's `auto_prepend_file` names. What it sets on the
server applies to every request: middleware, the deadline, cached routes,
`sendfile()`.

A program's `scripts()` and a folder are then served alike, as fast as PHP-FPM
behind nginx: on a page that runs two MySQL queries, 4,997 and 5,013 requests
a second (16 threads, the same machine).

Cairo's concurrency API (`Cairo\go()`, `async()`, `await()`, `select()`,
`Cairo\sleep()`, `offload()`, `Cairo\Pool`) works in a script as in a
handler, and the rest of Cairo's runtime loads only when a script uses it.

**Illustration: Classic mode: a fresh PHP request for every request.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::concurrency('classic');
Config::threads(2);

$http = new Server(':8080');
$http->scripts(__DIR__ . '/public');
$http->serve();
```

`public/report.php`:

```php
<?php
use function Cairo\{async, await, all};

$orders = async(fn () => count_rows('orders'));
$refunds = async(fn () => count_rows('refunds'));
echo json_encode(await(all([$orders, $refunds])));
```

1. Requests arrive. Go matches each path to a script under `public/`, as nginx's `try_files` does for PHP-FPM.
2. Each thread starts a new PHP request for its script, as a PHP-FPM worker does: the script loads its files, and its globals are its own.
3. The script runs on the thread's own stack, not in a fiber. `async()` starts two fibers of this request, and their queries go out at once.
4. `await()` lets the two fibers wait together on the thread's epoll. A query outside `async()` would hold the thread, as it holds a PHP-FPM worker.
5. Both counts arrive after one wait, and the script echoes its answer.
6. The PHP request ends and frees all it made. The next request on thread 1 starts from nothing again.

Two things are PHP-FPM's way: PHP turns `.` and spaces in the names of
cookies into `_` (`a.b` is `$_COOKIE['a_b']`), and an output of more than
1 MiB, or one that `flush()` sent, goes to the client while the script waits
on its thread, as a PHP-FPM worker does.

A server that has other routes beside `scripts()` prepares each request with
what the program had at `serve()`: its handlers, constants, functions and
settings. The scripts see those too, and each request costs more.

## Serving a folder

A folder needs no server.php: Cairo serves it as nginx and PHP-FPM do, in
classic mode.

```sh
cairo run wordpress/                  # the table above, with the folder as the document root
cairo run --listen :80 public/        # a front controller: Laravel, Slim, your own
```

With [`cairo run`](programs.md#choosing-the-mode) (from 0.21)
that is `cairo run wordpress/` and `cairo run --mode classic --listen :80
public/index.php`.

**Illustration: A folder, served as PHP-FPM serves it.** On the site this is animated; these are its code and its steps.

`terminal`:

```sh
cairo run --threads 2 public/
```

`public/index.php`:

```php
<?php
use function Cairo\{async, await, all};

$prices = async(fn () => fetch_prices());
$stock = async(fn () => fetch_stock());
[$p, $s] = await(all([$prices, $stock]));
render('home', ['prices' => $p, 'stock' => $s]);
```

1. `cairo run` got a folder, so it serves its scripts the way nginx and PHP-FPM do. There is nothing to declare.
2. Each request is PHP's own SAPI request. PHP itself fills `$_GET`, `$_POST`, `$_COOKIE` and `$_FILES`, and runs `index.php` with no Cairo PHP code around it.
3. Cairo's concurrency functions are there before the script runs. `async()` starts a fiber for each call.
4. `await()` lets both calls wait at the same time. The rest of Cairo's runtime loads only if the script uses it.
5. Both answers are in after one wait, and the page renders.
6. The answer goes out through Go and the PHP request ends. Every request behaves the same: nothing carries over to the next.

Name the folder, not the file in it: `cairo run public/index.php` runs that
page once and prints it, as `php public/index.php` does.
(`cairo serve public/index.php`, the older command, serves the folder with
that file as the front controller.) A Symfony app with
`cairophp/symfony-runtime` is the exception: its front controller [starts a
server itself](frameworks.md#symfony-through-its-front-controller).

The settings come from the command line, before the folder: `--listen`
(default `:8080`), `--threads` (default: one per CPU core; size it as you
would `pm.max_children`), `--timeout` (a request's deadline, as
`Middleware::timeout()` below), `--compress` (the answers leave compressed
for the clients that accept it, as [`$http->compress()`](compression.md) has
it for a program), `--php-ini`, `--watch`. Without `--timeout`, php.ini's
`max_execution_time` is the deadline, as under PHP-FPM, but in wall time
(PHP-FPM counts CPU time on Linux), and `set_time_limit()` does not change
it. It is the value that PHP itself reads for the server, also under an
`open_basedir`; one that php.ini gives inside a `[PATH=]` or `[HOST=]`
section does not count. With neither, a request has no deadline.

Apart from the deadline a folder has no Go middleware: that takes a program.

## What a script gets

As under PHP-FPM:

- `$_GET`, `$_POST`, `$_FILES`, `$_COOKIE`, `$_REQUEST` and `$_SERVER`, with
  `SCRIPT_FILENAME`, `SCRIPT_NAME`, `PHP_SELF`, `PATH_INFO`, `DOCUMENT_ROOT`,
  `SERVER_PORT`, `HTTP_HOST` and the request's headers, and `PHP_AUTH_USER`
  and `PHP_AUTH_PW` (or `PHP_AUTH_DIGEST`) from an `Authorization` header;
  `php://input` is the request's body.
- The script runs in the global scope, in its own directory, with
  `auto_prepend_file` and `auto_append_file`. `exit()` ends the script, and
  the functions it registered with `register_shutdown_function()` run before
  the request is answered.
- What it echoes, its `header()`, `setcookie()` and `http_response_code()` are
  the answer. `flush()` sends what was echoed so far, and
  `fastcgi_finish_request()` and `headers_send(103)` (Early Hints) work
  ([Streamed answers](streaming.md)).
- PHP's own sessions (`session_start()` or `session.auto_start`), one per
  request, which is stored before the answer goes
  ([what that means](isolated-mode.md#what-ends-with-a-request)).
- The environment functions work as under PHP-FPM. The request's CGI
  variables (`REQUEST_METHOD`, `REMOTE_ADDR`, `HTTP_HOST` and the other
  headers, `SCRIPT_FILENAME`, ...) are its environment: `getenv()` finds them
  first, `getenv()` with no name and `$_ENV` list them, and a change the
  script makes to `$_SERVER` does not change them. Then come what the
  request set with `putenv()` and the process's environment.
  `getenv($name, true)` skips the CGI variables.
- `putenv()` changes the request's own environment: no other request sees
  it, on its thread or another. The process's environment is only read:
  PHP's `putenv()` would write it while other threads read it, which crashes
  the process (Laravel's `.env` loader calls it on every request). This is
  the one difference from PHP-FPM, where each worker is a process of its
  own: C libraries that read the environment themselves (libpq, curl's proxy
  settings) do not see a `putenv()`.
- `$_SERVER` holds the request's variables, not the process's environment,
  as under PHP-FPM's default `clear_env = yes`; read the environment with
  `getenv()`.
- A fatal error ends that request only: the client gets a 500 and the thread
  takes the next request in a fresh PHP request.

The script runs on its thread's own stack, not in a fiber, as it does under
PHP-FPM: its own waits (PDO, curl, `sleep()`, streams) hold the thread, as
they would hold a PHP-FPM worker. The request's deadline
(`Middleware::timeout()`) still stops the script: one that computes, and one
that waits on a socket (PDO MySQL, streams) or in `sleep()`, which then throws
`Cairo\Context\DeadlineExceeded`, so a stuck query does not keep its thread
from the requests behind it. A wait inside curl or PDO PostgreSQL in the
script itself is not cut short. All of this holds in a fiber that the script
or one of its libraries makes itself (`new Fiber`), and after a
`Context::run()` on the script's own stack. Cairo's concurrency API still
works there: `Cairo\go()` and `async()` run a function in a fiber of the
request, whose waits overlap, and `await()`, channels, `select()`, `offload()`
and `Cairo\sleep()` let those fibers run while the script waits ([Concurrency
API](concurrency.md)).

## Database connections

Each request is a new PHP request, so a script that connects to its
database opens a new connection for every request, as it does under
PHP-FPM. A persistent connection stays with the thread from one request to
the next:

```php
$pdo = new PDO($dsn, $user, $password, [PDO::ATTR_PERSISTENT => true]);
```

On a request that runs two MySQL queries this took the CPU time per request
from 757 to 630 µs (about 20% more requests a second); PHP-FPM gains about
as much. A persistent connection is one per thread, so the database sees
up to `threads()` connections, and what a request leaves on it (an open
transaction, a lock, session variables) is there for the next request on
that thread: end transactions in the script.

## Threads

A PHP thread runs one request at a time, as a PHP-FPM worker does, so
`threads()` is the number of requests served at once: size it as you would
`pm.max_children`. Requests that arrive while every thread is busy wait in
Go, in one queue ([overload](overload.md) says in which order). Turn on opcache (it is on in the
official image): each request loads the app's files again, as under PHP-FPM.

Each request starts a PHP request on the same system thread, which keeps its
PHP resources: starting a new thread for each request would cost about four
times the request itself.

## WordPress

WordPress 6.8 installs and runs in classic mode: the installer, the home page,
posts, comments, search and feeds, logging in, the dashboard and its settings,
pretty permalinks, the REST API, media uploads and wp-cron. Name its folder,
or put `server.php` next to it, as above, and set `DB_HOST` in `wp-config.php`
to your database. Set `WP_HOME` and `WP_SITEURL` if WordPress runs behind a
proxy.

Its home page and a post, on the same machine (2 cores for the server, 4 PHP
workers each, the same `php.ini` with opcache, 16 connections, 5 alternating
rounds of 8 s):

| | Cairo classic | FrankenPHP (`php_server`) | nginx + PHP-FPM |
|---|---|---|---|
| home page | 65.4 req/s | 67.0 | 72.5 |
| a post | 54.8 req/s | 57.6 | 61.1 |

PHP-FPM runs a PHP built without thread safety (NTS), which a threaded server
such as Cairo cannot use; that is likely part of its lead, but it was not
measured apart.

## Classic, isolated or fibers

- **Classic**: every request is a new PHP request. For script apps. The
  slowest of the three, as PHP-FPM is, because every request loads the app.
- **[Isolated](isolated-mode.md)**: a PHP thread boots the app once and runs
  its requests one after another. For apps with a front controller that keep
  state in globals (Laravel through Octane, Symfony).
- **Fibers** (the default): a thread runs many requests at once. For apps
  whose code keeps no request state in statics and globals.

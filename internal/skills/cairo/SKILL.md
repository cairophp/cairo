---
name: cairo
description: Build, run and deploy PHP apps on Cairo, the PHP application server in one Go binary (cairophp/cairo). Use when code has a server.php returning a Cairo\App or starting its own Cairo servers, uses Cairo\ classes, the cairo binary or its images, or is served by cairophp/laravel, cairophp/laravel-octane or cairophp/symfony-runtime.
---

# Building apps on Cairo

Cairo is a PHP application server in one static Linux binary. You
declare HTTP and gRPC servers in PHP (`server.php`); Go does all the
networking and hands each request to a PHP thread, where it runs in a fiber
of its own. A wait in PHP (PDO MySQL/PostgreSQL, curl, streams, `sleep()`,
many C extensions) suspends only its fiber, so one PHP thread serves many
requests at once. The binary is also PHP's command line (`cairo php`).
From 0.18 an app usually runs it through the cairo CLI (cairophp/cli, on
Linux, macOS and Windows), which installs the release that the app's
`cairo.yml` and `cairo.lock` pin: [references/cli.md](references/cli.md).

This skill describes Cairo v{{version}}: `cairo skills publish` of that
binary wrote it into this app. After the app moves to another Cairo, run
`cairo skills publish` again (with `--laravel` or `--symfony` for an app
on one of them). A Laravel app then also has the skill `cairo-laravel`,
and a Symfony app `cairo-symfony`: read that one too.

This skill is for code that **uses** Cairo. For changes to Cairo itself, read
`AGENTS.md` in the cairophp/cairo repository instead.

## Where the truth is

Your memory of Cairo is likely stale: before 1.0 a minor release may
change the PHP API (patch releases do not), and features arrive in most
minors. Check before you write.

1. `cairo version` says which release you are on (the CLI's prints the
   app's Cairo; `cairo.lock` has the exact release). Read the "Upgrading"
   note in `CHANGELOG.md` of cairophp/cairo before moving to a new minor,
   and move with `cairo upgrade`.
2. The stubs are the exact PHP API: `composer require --dev cairophp/stubs:^{{minor}}`,
   then read `vendor/cairophp/stubs/cairo.php` (signatures and docblocks).
   Never `require` the stubs: the binary declares those classes.
3. The full docs of this release are beside this skill, as Markdown:
   [docs/README.md](docs/README.md) is the index (guides, then the
   reference), [docs/api.md](docs/api.md) lists every class and function.
   Read the page of a feature before using an option this skill does not
   show. The latest docs are at https://cairophp.github.io/docs/llms.txt.
4. Runnable examples: `examples/` in cairophp/cairo, one folder per feature.
5. `cairo funcs` lists the native functions and routes a binary has; `cairo php -m` its
   extensions.

## The mental model

- `cairo serve server.php` runs `server.php` once to read the declaration
  (servers, routes, settings), then starts the PHP threads (one per CPU the
  process may use by default: a container's CPU limit counts), and **every
  thread runs `server.php` again** to get its own handlers. So `server.php`
  must be cheap, deterministic and side-effect free per thread: build pools, clients and config there, never connect or
  do I/O at the top level unless every thread should.
- `server.php` returns the `Cairo\App`. `http()`, `get()`, `grpc()` describe
  servers; they serve nothing themselves.
- **A program is the other way to write a server**, in runtimes after 0.20:
  `cairo run file.php` runs the file once, as Go runs `main()`, with
  `new Cairo\Http\Server(':8080')`, a `serve()` that waits, tasks beside the
  servers, and copies of the handlers on the PHP threads. Its rules differ
  from those above: [references/programs.md](references/programs.md).
- A handler is `fn (Request $req, Context $ctx): Response`. A
  `[Controller::class, 'method']` handler's class is instantiated **once per
  thread** with no arguments, so it must hold no request state.
- Go answers what needs no PHP: 404s, static files, cached responses,
  health and metrics, compression, TLS, topics.
- `PHP_SAPI` is `cairo` in the server and `cli` under `cairo php`.
- Nothing about a request outlives it in PHP unless you put it in a static,
  a global or a long-lived object, and in fiber mode those are shared by
  every request on the thread.

## Pick the mode first

| The code | Mode | How |
|---|---|---|
| New code, state only in locals, `Request`, `Context` | **fibers** (default) | nothing to set |
| Keeps the current request in globals/statics/singletons, needs `$_GET`, `echo`, `header()`, `session_start()` | **isolated** | `$app->concurrency('isolated')` |
| A set of scripts (WordPress, phpMyAdmin, legacy) | **classic** | `cairo serve public/` or `concurrency('classic')` + `$http->scripts($dir)` |
| Laravel | runtime or Octane | `cairophp/laravel` (fibers, worlds) or `cairophp/laravel-octane`: the `cairo-laravel` skill |
| Symfony | runtime | `cairophp/symfony-runtime`, `cairo serve public/index.php`: the `cairo-symfony` skill |
| Several servers and background tasks in one file, main code that runs once | program (fibers) | `cairo run server.php`: [references/programs.md](references/programs.md) |
| A command, worker, cron, migration | CLI | `cairo php script.php`, or `cairo run script.php` |

The mode is per app (per `server.php`), for all its servers. `go()`, `async()`,
`await()`, `offload()`, channels and deadlines work in every mode. Details:
[references/modes.md](references/modes.md).

## A server, start to finish

```php
<?php // server.php
declare(strict_types=1);

use Cairo\{App, Context, Middleware, Pool};
use Cairo\Http\{Request, Response};

$app = new App();

// Built per thread; each fiber gets its own connection.
$db = new Pool(
    fn () => new PDO(getenv('DB_DSN'), getenv('DB_USER'), getenv('DB_PASSWORD')),
    max: 16,
    acquireTimeout: 2.0,
);

$http = $app->http(':8080');
$http->use(Middleware::requestId())
     ->use(Middleware::timeout(10));          // every request gets a deadline: 504 past it

$http->get('/users/{id}', function (Request $req, Context $ctx) use ($db): Response {
    $id = filter_var($req->param('id'), FILTER_VALIDATE_INT);
    if ($id === false) {
        return Response::json(['error' => 'bad id'], 400);
    }
    $row = $db->with(function (PDO $pdo) use ($id): array|false {
        $st = $pdo->prepare('SELECT id, name FROM users WHERE id = ?');
        $st->execute([$id]);
        return $st->fetch(PDO::FETCH_ASSOC);
    });
    return $row ? Response::json($row) : Response::json(['error' => 'not found'], 404);
});

$app->http('127.0.0.1:9100')->metrics()->health();   // monitoring, never public

return $app;
```

```sh
cairo serve server.php --watch      # development: reloads on file changes
```

Flags stand on either side of the file (`cairo serve --threads 4 server.php
--watch` reads both); a second file is an error, and after `--` nothing is a
flag.

## Settings in cairo.yml

An app may keep its settings beside its code in `cairo.yml` (versions,
entry, php.ini, threads, limits, servers, detectors) and leave `server.php`
the routes. `cairo serve` with no file runs the file's `app.entry`, and
`new App()` starts from the file: `$app->http()` with no address returns
its server. The file is strict, and a setting set in both places stops
the server. With a `cairo.yml` and no `php_ini` in it, PHP has Cairo's
defaults alone. `cairo init` of the CLI writes one, with a production
`php.ini`. Format, rules and the admin API (`cairo admin stats`,
`reload`, `logs -f`): [references/config.md](references/config.md).

## Rules that keep an app correct

1. **Fiber mode: no request state in statics or globals.** Requests on a
   thread run side by side; a static set by one is read by another. Use
   locals, `Request`, `Context::set()/get()`, or
   `RequestLocal::register(Class::class, 'prop')` for code you cannot
   change. Turn on `$app->detectLeaks()` while testing.
2. **Fiber mode: no superglobals.** `$_GET`, `$_POST`, `$_SERVER`,
   `$_COOKIE`, `filter_input()` are empty. Read `$req->query()`,
   `form()`, `json()`, `header()`, `file()`. `session_start()` throws.
3. **One connection per fiber.** Never share a PDO, Redis client or socket
   across requests in fiber mode: use `Cairo\Pool` (or one per request).
4. **Never hold the thread.** Waits through hooked I/O suspend the fiber.
   PHP code that computes gives way to the thread's other requests every
   5 ms (time slices, fiber mode, on by default), but one long call of a C
   function does not (an image resize, a PDF, a big `json_decode()`,
   `password_hash()` with a high cost), and computing still takes a CPU
   from the requests: move work that takes milliseconds of CPU to
   `Cairo\offload()`. Find offenders with `$app->detectBlocking(0.1)` and
   `$app->heavyRoutes(0.05)`. A slice can end between two statements, so
   code that reads a value the thread's requests share, computes and
   writes it back calls `Cairo\keepTurn()` first
   ([references/concurrency.md](references/concurrency.md)).
5. **Give every server a deadline** (`Middleware::timeout()`); take streams,
   SSE and WebSockets out of it with `->noTimeout()` on the route.
6. **Let `DeadlineExceeded`/`Canceled` propagate.** Clean up with
   `Cairo\defer()`, which also runs where the deadline skips `finally`; do
   cleanup that must reach a server under `$ctx->withoutCancel(2)->run(...)`.
7. **Set thread-wide PHP state once, in `server.php`:** `ini_set()`,
   `date_default_timezone_set()`, `setlocale()`. In a request they change
   every request on the thread. `set_time_limit()` does nothing; use
   `Middleware::timeout()`.
8. **Read secrets with `getenv()`**, never from code or the image.
9. **Pin the minor version** everywhere: image `ghcr.io/cairophp/cairo:{{minor}}`,
   stubs `^{{minor}}`, builder `cairo-builder:{{minor}}-php8.6`.

## Reference files

Read the one that matches the task; each is self-contained.

| File | Read it for |
|---|---|
| [references/modes.md](references/modes.md) | Fibers, isolated, classic, no declaration, `cairo php`: what each gives and costs, fiber safety |
| [references/programs.md](references/programs.md) | `cairo run`: a file that runs once, servers with no `App`, what handlers share, scripts, how it ends |
| [references/http.md](references/http.md) | Routes, `Request`/`Response`, middleware, limits, uploads, static files, sendfile, cache, compression, streams, SSE, WebSockets, topics, HTTPS |
| [references/grpc.md](references/grpc.md) | `.proto`, `cairo gen`, services, streams, status codes, the gRPC client |
| [references/concurrency.md](references/concurrency.md) | `go()`, `WaitGroup`, `Group`, what a failed task does, `async`/`await`/`all`, channels, `select`, locks (`Mutex`, `Semaphore`, `Once`, `Cond`), what every thread shares (`Atomic`, `Map`, `Channel::named()`, `Mutex::named()`, `Semaphore::named()`, `Once::named()`), `Context` and deadlines, `offload()`, `Pool`, request state, `RequestLocal`, finding races, worlds |
| [references/nonblocking.md](references/nonblocking.md) | Which waits are hooked, C extensions and their levels, `nonBlocking()`/`blocking()`, transactions, persistent connections, finding blocking code |
| [references/frameworks.md](references/frameworks.md) | Which package serves which framework, PSR-15 apps (Slim, Mezzio), WordPress and scripts. Laravel and Symfony in depth: the `cairo-laravel` and `cairo-symfony` skills |
| [references/native.md](references/native.md) | Native functions in Go and Rust, `Native\` functions, Go and Rust routes (`GoRoute`, `RustRoute`), Go/Rust calling PHP handlers, the builder image |
| [references/config.md](references/config.md) | `cairo.yml` (every setting, precedence, `${ENV}`), `server.php` with it, the admin API and `cairo admin` |
| [references/cli.md](references/cli.md) | The cairo CLI: `cairo.lock`, the runtime it installs, `init`, `upgrade` (and `--cli`), `ext`, `build`, `docker`, Docker on macOS and Windows |
| [references/deploy.md](references/deploy.md) | Install, images, extensions, `php.ini`, threads and memory, recycling, reload, signals, observability, `cairo php`, workers, production checklist |
| [docs/README.md](docs/README.md) | The full documentation of this release: every guide and reference page, one Markdown file each |
| [references/pitfalls.md](references/pitfalls.md) | Symptoms and their fixes: wrong user's data, 404 on everything, a stalled thread, `Cannot redeclare`, and more |

## Workflow for an agent

1. Run `cairo version`; if it is not v{{version}}, run `cairo skills publish`
   and read the skill again. Read the stubs for every class you use.
2. Decide the mode (table above) and say why.
3. Write `server.php`; start it with `cairo serve` (`cairo serve server.php`
   without a `cairo.yml`) and hit it with `curl`. The runtime is Linux only:
   on macOS/Windows the CLI runs it in Docker by itself; without the CLI use
   `docker run --rm -it -p 8080:8080 -v "$PWD":/app ghcr.io/cairophp/cairo:{{minor}}`.
4. Prove concurrency where it matters: with `$app->threads(1)`, 50
   concurrent requests to a route that waits 1 s should finish in about 1 s
   (`time (seq 50 | xargs -P 50 -I{} curl -s -o /dev/null localhost:8080/slow)`).
5. Test with `detectBlocking()` and `detectLeaks()` on, and in fiber mode
   with `cairo serve --race` under concurrent requests (exit status 66 is a
   race); remove them for production (they cost per request).
6. For production read [references/deploy.md](references/deploy.md) and
   go through its checklist.

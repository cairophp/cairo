---
name: cairo-symfony
description: Serve and write Symfony apps on Cairo through cairophp/symfony-runtime (cairo serve public/index.php, APP_RUNTIME_OPTIONS, fiber or isolated mode, sessions with CairoSymfonyBundle). Use for any Symfony work in an app that Cairo serves or will serve.
---

# Symfony on Cairo

Read the `cairo` skill first: it has Cairo itself (modes, deadlines,
deployment). This one is what changes for a Symfony app. `cairo skills publish --symfony` of
Cairo v{{version}} wrote it (run that again after the app moves to
another Cairo); `cairophp/symfony-runtime` has versions of its own,
so check the installed one (`composer show cairophp/symfony-runtime`) and
its README in `vendor/` when an option here is not there.

The `cairo` skill has the full docs of the release beside it: the guide
[A Symfony app on Cairo](../cairo/docs/symfony.md) builds such an app step by step, and
[Frameworks](../cairo/docs/frameworks.md) is the reference.

## Set it up

```sh
composer require cairophp/symfony-runtime
```

Name the runtime in `composer.json`, then `composer dump-autoload`:

```json
"extra": { "runtime": { "class": "Cairo\\Symfony\\Runtime" } }
```

(or set `APP_RUNTIME=Cairo\\Symfony\\Runtime` in the environment), and serve
the front controller as it is:

```sh
cairo serve public/index.php
cairo serve public/index.php --watch          # development
APP_RUNTIME_OPTIONS='{"listen":":8000","in_flight":16}' cairo serve public/index.php
```

No `server.php`, no change to `public/index.php`. Files under `public/` are
served by Go; every other path goes to the kernel. Outside `cairo serve`
(`bin/console`, PHP-FPM, PHPUnit) the runtime is Symfony's own, so the same
code runs everywhere.

With a `cairo.yml` in the project root (Cairo 0.18; `cairo init --symfony`
of the cairo CLI writes one, with `app.entry: public/index.php`), `cairo
serve` there reads it: the kernel is served on the file's HTTP server (the
`listen` option is not used), and what the file sets wins over the options
below (`threads`, `app.mode` over `concurrency`, `limits.max_in_flight` over
`in_flight`, `limits.max_requests`, `public_dir`).

| Option (`APP_RUNTIME_OPTIONS` JSON, or `extra.runtime`) | Default | Meaning |
|---|---|---|
| `listen` | `:8080` | the HTTP server's address |
| `concurrency` | `fibers` | or `isolated`: one request at a time per thread |
| `in_flight` | 8 | fiber mode: requests per thread at once, each with a kernel of its own |
| `timeout` | 30 | seconds before the request is stopped and answered 504 |
| `threads` | Cairo's | PHP threads |
| `max_requests` | Cairo's | requests before a thread is replaced |

## Fiber mode (the default)

Each request in flight on a thread gets a kernel of its own, booted on
first need and reused after `terminate()`, with Symfony's `kernel.reset`
(services tagged `kernel.reset`, `ResetInterface`) before its next
request. While one request waits (Doctrine, HttpClient, `sleep()`) the
others run.

What that means for code:

- **Services are per kernel, not per request.** A service that keeps the
  current request, user or tenant in a property must implement
  `Symfony\Contracts\Service\ResetInterface` (or be tagged `kernel.reset`)
  so the next request on that kernel does not see it. This is the
  rule of every server that keeps a kernel; take `RequestStack`,
  `Security`/`TokenStorage` and the like from the container per call.
- **Statics and globals are the thread's**, shared by every kernel on it:
  never keep request data in a `static` property, a function `static` or a
  global.
- **Thread-wide PHP state**: `ini_set()`, `date_default_timezone_set()`,
  `setlocale()` change every request on the thread; set them once
  (`config/packages`, `php.ini`). The default locale of intl is each
  request's own (Cairo 0.13.2 and later), so `Request::setLocale()` and the
  formatters work per request.
- **Read the `Request`, return a `Response`**: a controller's `echo` goes to
  the server's output, not to the client.
- **Connections**: each kernel holds its own Doctrine connection, so a
  server opens up to `threads × in_flight`; keep that under the database's
  limit. Raise `in_flight` for apps that mostly wait, keep it for apps that
  compute.

### Sessions

PHP's session module has one session per thread, which requests side by
side cannot share. `Cairo\Symfony\CairoSymfonyBundle` gives each request
its own: Symfony's session service on a storage that bypasses PHP's
module. Flex registers it; without Flex add it to `config/bundles.php`:

```php
Cairo\Symfony\CairoSymfonyBundle::class => ['all' => true],
```

- The app's `framework.session` settings apply: cookie, lifetime, garbage
  collection, `handler_id` (files by default, or Symfony's PDO or Redis
  handler).
- An unknown id from a cookie is never adopted (a fresh 128-bit id, like
  `session.use_strict_mode`). With the files handler a session is locked
  while a request has it open, as under PHP-FPM.
- Sessions are stored with `serialize()`, not PHP's session format:
  switching between this and PHP-FPM or isolated mode signs visitors out
  once.
- An app with `framework.session` and without the bundle (or with
  `session.storage.factory.php_bridge`) is served **isolated**, logged
  once, and `"concurrency":"fibers"` is refused for it.

## Isolated mode

`"concurrency":"isolated"`: each thread boots the kernel once and runs one
request at a time, as a worker of RoadRunner does. Use it for an app
whose services are not yet reset-safe, then move to fibers once
`ResetInterface` covers them.

## Deadlines and clients that leave

Past `timeout` the client gets 504 and the request's waits throw
`Cairo\Context\DeadlineExceeded`; code that catches it and goes on is
unwound 50 ms later like `exit()`. A client that leaves does not stop its
request (it runs to its end or its timeout, so the kernel and its
connection stay whole); a streamed response stops when its client is gone.

## Routes beside the kernel's (config/cairo.php)

`config/cairo.php` returns `static function (Cairo\Http\Server $http): void`,
which each thread calls before the kernel's fallback. Put a hot route that
needs nothing of the kernel there, answered in Go or Rust with no PHP:
`$http->get('/api/posts', new Cairo\Http\GoRoute('posts.feed'));`
(`RustRoute` for Rust). No firewall, listener or session runs for it, and a
Symfony route with the same method and path is never reached (logged).

## When the runtime is not enough

Need gRPC, metrics, Go middleware, WebSockets or several servers? Write a
`server.php` (see the `cairo` skill) and hand Symfony to it with
`$http->fallback($kernel)`. Then keeping requests apart is yours: start
isolated (`$app->concurrency('isolated')`).

## Deploying

```dockerfile
FROM ghcr.io/cairophp/cairo:{{minor}}
COPY --chown=cairo:cairo . /app
ENV APP_ENV=prod APP_RUNTIME_OPTIONS='{"listen":":8080"}'
CMD ["serve", "public/index.php"]
```

- In the build: `composer install --no-dev --optimize-autoloader
  --classmap-authoritative`, `composer dump-env prod`,
  `cairo php bin/console cache:warmup`.
- `--watch` takes the directory above `public/` as the app.
- Messenger consumers, the scheduler and migrations are commands:
  `cairo php bin/console messenger:consume async`,
  `cairo php bin/console doctrine:migrations:migrate -n`.
- New code: send `SIGUSR1` (reload, no request fails); a changed `.env`
  needs a restart.

## Checklist for a Symfony change on Cairo

1. Is the runtime named (`extra.runtime.class` or `APP_RUNTIME`) and which
   mode is the app in?
2. Every service that keeps per-request data resets (`ResetInterface`).
3. Nothing per request into statics, globals, `ini_set()`, `setlocale()`.
4. Sessions: the bundle is registered for fiber mode.
5. Connections: `threads × in_flight` fits the database.
6. Run the tests, then the app under real concurrent traffic with
   `cairo serve public/index.php` and check that each user sees only their
   own data.

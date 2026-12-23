# Frameworks: PSR-15, Symfony and Laravel

Route handlers and `$http->fallback()` also accept framework objects:

```php
$http->fallback($psr15Handler);   // Psr\Http\Server\RequestHandlerInterface (Slim, Mezzio, ...)
$http->fallback($symfonyKernel);  // Symfony\Component\HttpKernel\HttpKernelInterface
$http->fallback($laravel->make(Illuminate\Contracts\Http\Kernel::class));
$http->post('/webhooks/{source}', new WebhookHandler());   // PSR-15 on one route
```

`fallback()` takes every request that no route or static path matches, with
any method. PSR-15 handlers get a PSR-7 request built with nyholm/psr7 or
guzzlehttp/psr7, whichever is installed. It carries headers, query, cookies,
the parsed form, uploaded files, and route parameters as attributes. Symfony
and Laravel kernels get an HttpFoundation request, and `terminate()` runs
after the response is sent and may use the database as a handler does. That
request is made as a front controller under PHP-FPM makes it
(`Request::createFromGlobals()`): from what `$_GET`, `$_POST`, `$_COOKIE`,
`$_FILES` and `$_SERVER` would hold, by the request class's constructor, or
by the factory the app gave Symfony (`Request::setFactory()`). So it has the
headers its client sent and no others, and `getRequestUri()` is the client's
own text.
Streamed responses (`StreamedResponse`, Laravel's `response()->stream()`
and `eventStream()`) are sent while their callback writes them, and file
responses are sent in pieces, or by Go once the app trusts `X-Sendfile`:
see [Streamed answers](streaming.md). The request's
`Cairo\Context` is the `cairo.context` attribute. `Cairo\Http\Adapter` does the
conversions by hand: `psr15()`, `symfony()`, `toPsr7()`, `fromPsr7()`,
`toSymfony()` and `fromSymfony()`.

A Laravel or Symfony app that has a [cairo.yml](configuration.md) is served
on the file's HTTP server, and what the file sets wins over the package's
own options ([Frameworks](configuration.md#frameworks)). `cairo init
--laravel` or `--symfony` of the [cairo CLI](cairo-cli.md#cairo-init) sets
such an app up.

The Laravel package ([cairophp/laravel](https://github.com/cairophp/laravel))
takes database connections and Redis clients from pools of the thread. What
a request leaves on such a connection (session variables, the time zone, the
transaction isolation, temporary tables, locks) reaches the next request that
has it unless its `pool` entry says `'reset' => true`: on PostgreSQL the
session is made as new (`DISCARD ALL`), on SQLite a changed connection is
closed, and on MySQL and MariaDB the connection is not pooled. The
package's README has the table for each driver.

Most framework apps keep request state in services and globals, so run them
with `->concurrency('isolated')` until they are known to be fiber-safe. See
`examples/frameworks`. PSR-15 apps find their PSR-7 objects by themselves:
Cairo builds the request with nyholm/psr7, guzzlehttp/psr7,
php-http/discovery, laminas-diactoros (Mezzio) or slim/psr7, whichever is
installed. Which apps were tested, and how: [Compatibility](compatibility.md).

## Symfony, through its front controller

A Symfony app needs no `server.php`. Install the runtime package, as for
FrankenPHP's `runtime/frankenphp-symfony`:

```sh
composer require cairophp/symfony-runtime
```

name its runtime class in `composer.json` (then `composer dump-autoload`), or
in `APP_RUNTIME` in the environment:

```json
"extra": {
    "runtime": {
        "class": "Cairo\\Symfony\\Runtime"
    }
}
```

and serve the app's own front controller:

```sh
cairo serve public/index.php
```

Symfony's `public/index.php` hands the app to its Runtime component
(`vendor/autoload_runtime.php`), which makes the runtime class it was given.
Under `cairo serve`, `Cairo\Symfony\Runtime` builds the HTTP server for the
kernel, with `public/` as the [document root](#the-document-root), and serves
it on every PHP thread; anywhere else (`bin/console`, PHP-FPM, tests) it is
Symfony's own runtime, so nothing else changes. `.env` files are read as
Symfony reads them. The package is
[cairophp/symfony-runtime](https://github.com/cairophp/symfony-runtime); it
needs Cairo 0.12 or later, and 0.13.2 for a site in several languages.

The runtime takes options from `APP_RUNTIME_OPTIONS` (JSON) or from
`extra.runtime` in `composer.json`, as Symfony's own runtimes do:

| Option | Default | |
|---|---|---|
| `listen` | `:8080` | The address of the HTTP server |
| `concurrency` | `fibers` | `fibers`: a thread runs many requests at once, each with a kernel of its own. `isolated`: one request at a time per PHP thread |
| `in_flight` | `8` | Fiber mode: the requests a thread has under way at once ([`maxInFlight()`](supervision.md)) |
| `timeout` | `30` | The seconds a request may take before it is stopped and answered with a 504 |
| `threads` | Cairo's default | PHP threads |
| `max_requests` | none | Recycle a thread after this many requests ([supervision](supervision.md)) |

```sh
APP_RUNTIME_OPTIONS='{"listen":":80","threads":16}' cairo serve public/index.php
```

```json
"extra": {
    "runtime": {
        "class": "Cairo\\Symfony\\Runtime",
        "listen": ":8080",
        "in_flight": 16
    }
}
```

In fiber mode, the default, a thread runs many requests at once and gives
each request in flight a kernel of its own: a kernel's services never hold
two requests. A kernel goes back to its thread after `terminate()`, and
Symfony resets the services that hold a request's state (`kernel.reset`)
before its next request. Each kernel has its own container and its own
database connection, so `in_flight` bounds what a thread holds; requests
beyond it wait for a place. In isolated mode one kernel serves the requests
of its thread one after another, as under FrankenPHP's worker mode.

In both modes a request runs on when its client leaves, as under PHP-FPM,
until its `timeout`: a wait that ended with the client would cut the
database connection it waited on. A streamed response stops with its
client.

**Sessions.** Symfony's sessions are PHP's own (`session_start()`), one for
a thread, which requests side by side cannot share. The package's bundle,
`Cairo\Symfony\CairoSymfonyBundle` (Symfony Flex registers it; without
Flex, add it to `config/bundles.php`), gives a fiber-mode app sessions that
are their requests' own: Symfony's session service on a storage that does
not go through PHP's session module, with the cookie, lifetime and save
handler of `framework.session` (the files of the save path, or the app's
handler service). With the files, a session's file is a regular file of
the server's user, made 0600, never a link (as PHP's own handler has it);
with no save path, they are in a directory of their own in the system's
temporary directory, 0700, which is refused when anyone else may use it.
An id that the store does not know is never taken over;
with the files a session is locked while a request has it open, so two
requests of one visitor take turns; and the data is stored with
`serialize()`, not in PHP's session format, so a session written under
PHP-FPM or in isolated mode starts empty in fiber mode, and the other way
round. An app with sessions and without the bundle is served in isolated
mode, which the log says once, and `"concurrency": "fibers"` is refused for
it.

The locale that Symfony sets for each request (`Request::setLocale()`,
which sets PHP's default locale) is the request's own in fiber mode from
Cairo 0.13.2 ([the default locale](request-local.md#the-default-locale)); on
an older Cairo it is the thread's, and a site that answers in several
languages belongs in isolated mode there. What fiber mode does not keep
apart is what the app's own code has once for a thread: static properties
and globals.

`--watch` and the [reload signal](reload.md) work with the front controller:
the app's directory is the one above `public/`.

For more than these options (gRPC servers, metrics, middleware), write a
`server.php` and give it the kernel: `$http->fallback($kernel)`, as above.

A framework's runner of your own can do what the package does: build a
`Cairo\\App` in the file that `cairo serve` runs and call `$app->serve()`,
which serves until the thread is told to stop and then returns, instead of
returning the App (`examples/serve`).

## The document root

`$http->publicDir($dir)` serves the files under `$dir` at their own paths, the
way nginx or Caddy serves a document root, and sends every other request to
the routes and `fallback()`:

```php
$http->publicDir(__DIR__ . '/public');   // /build/app.css, /favicon.ico, /robots.txt
$http->fallback($kernel);                // everything else
```

Go serves the files; no PHP runs for them. Only GET and HEAD requests for
regular files are served. PHP code and hidden files and directories (`.env`,
`.git/`) are never served as files: those paths go to the app. PHP code is
any file whose name ends in `.php`, `.phtml`, `.pht`, `.phar` or `.inc`, or
has `.php` with more behind it (`config.php.bak`, `index.php~`, `page.php5`:
what an editor or a deploy leaves of a script). The one hidden directory served is a top-level `.well-known`
(`security.txt`, ACME challenges, app links). Paths cannot leave `$dir`, and
symlinks that point outside it are not followed.

`$http->static($prefix, $dir)` serves the files under `$dir` at `$prefix` by
the same rules, and answers 404 for every other path under `$prefix`: no PHP
code, no hidden file, nothing outside `$dir`, and no directory listing. A
directory is served by its `index.html` when it has one.

```php
$http->static('/assets', __DIR__ . '/assets');   // /assets/app.js, /assets/docs/ (its index.html)
```

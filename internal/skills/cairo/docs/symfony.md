# A Symfony app on Cairo

A Symfony app runs on Cairo through its own front controller, with
Symfony's Runtime component, the way it runs on FrankenPHP: no
`server.php`, and `public/index.php` unchanged. You will serve a new
Symfony app, see its requests wait side by side on one thread, keep a
session, and add what only a `server.php` can give it: metrics, a gRPC server beside
it, middleware.

**You need:** Cairo ([Your first app](first-app.md) installs it) and
Composer. The binary runs Composer too, so no other PHP is needed.

## 1. A new app

```sh
cairo php /usr/local/bin/composer create-project symfony/skeleton:"7.4.*" shop
cd shop
cairo php /usr/local/bin/composer require cairophp/symfony-runtime
```

(Or `composer` as usual, if a PHP is installed. The path is where Composer
lives on your machine.) Then tell Symfony's runtime to use Cairo's, in
`composer.json`:

```json
"extra": {
    "runtime": {
        "class": "Cairo\\Symfony\\Runtime"
    }
}
```

and regenerate the autoloader, which is where Symfony reads the setting
from:

```sh
cairo php /usr/local/bin/composer dump-autoload
```

## 2. Serve it

```sh
cairo serve public/index.php
```

```
level=INFO msg="http server listening" addr=0.0.0.0:8080 routes=1 tls=false
```

`http://localhost:8080/` shows Symfony's welcome page. What happened:
`cairo serve` saw that `public/index.php` hands the app to Symfony's
runtime, and Cairo's runtime declared an HTTP server for the kernel, with
`public/` as the document root: files there are sent by Go, every other
path goes to the kernel. A PHP thread boots the kernel once and keeps it,
as under FrankenPHP's worker mode, and Symfony resets the services that
hold a request's state (`kernel.reset`) before each request. The runtime
serves in **fiber mode**: a thread runs several requests at once, each with
a kernel of its own, and while one waits on the database or an HTTP call
the others run (step 4).

Outside `cairo serve` nothing changes: `bin/console`, your tests and
PHP-FPM use Symfony's own runtime with the same front controller.

Add a controller to see it answer:

```php
<?php // src/Controller/HelloController.php
namespace App\Controller;

use Symfony\Component\HttpFoundation\JsonResponse;
use Symfony\Component\Routing\Attribute\Route;

final class HelloController
{
    #[Route('/hello/{name}')]
    public function __invoke(string $name): JsonResponse
    {
        return new JsonResponse(['hello' => $name, 'pid' => getmypid()]);
    }
}
```

```sh
curl localhost:8080/hello/symfony
```

Code changes need new threads, since a booted kernel keeps its code: start
the server with `--watch` while you work, and the threads are replaced
whenever a file under the app changes.

## 3. Options

The runtime takes its options from `extra.runtime` in `composer.json`, or
`APP_RUNTIME_OPTIONS` as JSON:

```sh
APP_RUNTIME_OPTIONS='{"listen":":8000","threads":16,"max_requests":10000}' cairo serve public/index.php
```

| Option | Default | |
|---|---|---|
| `listen` | `:8080` | The address of the HTTP server |
| `concurrency` | `fibers` | `fibers`, or `isolated` for one request at a time on a thread |
| `in_flight` | `8` | Fiber mode: the requests a thread has under way at once, each with a kernel of its own |
| `timeout` | `30` | The seconds a request may take before it is stopped and answered with a 504 |
| `threads` | one per CPU core | PHP threads |
| `max_requests` | none | Replace a thread with a fresh one after this many requests |

A server runs `threads` times `in_flight` requests at once, and keeps that
many kernels and database connections at most. Requests that wait a lot
(a slow query, a call to another service) want a higher `in_flight`;
requests beyond it wait for a place.

## 4. Requests side by side

Give the app a controller that waits, as a slow query or a call to another
service does:

```php
<?php // src/Controller/SlowController.php
namespace App\Controller;

use Symfony\Component\HttpFoundation\JsonResponse;
use Symfony\Component\Routing\Attribute\Route;

final class SlowController
{
    #[Route('/slow')]
    public function __invoke(): JsonResponse
    {
        usleep(500_000);

        return new JsonResponse(['waited' => 0.5]);
    }
}
```

and serve it on one thread:

```sh
APP_RUNTIME_OPTIONS='{"threads":1}' cairo serve public/index.php
```

Eight requests at once take 0.53 s on that one thread: each waits its half
second while the others wait theirs. Sixteen take 1.04 s, because
`in_flight` is 8 and the second eight wait for a place. With
`"concurrency": "isolated"` and one thread, four take 2.02 s, one after
the other.

Each request in flight has a kernel of its own, so a kernel's services
never hold two requests, and the locale that Symfony sets for a request
(`Request::setLocale()`) is that request's own. What a request keeps in a
static property or a global is the thread's, though:
[Which mode does my app need?](choose-a-mode.md) has the checks.

### Sessions

PHP has one session for a thread, which requests side by side cannot
share. The package brings a bundle, `Cairo\Symfony\CairoSymfonyBundle`,
that gives each request a session of its own: Symfony's session service as
it is, with the cookie, the lifetime and the save handler of
`framework.session`. Symfony Flex registered it in `config/bundles.php`
when you installed the package, so the skeleton's sessions work as they
are:

```php
<?php // src/Controller/VisitsController.php
namespace App\Controller;

use Symfony\Component\HttpFoundation\JsonResponse;
use Symfony\Component\HttpFoundation\Request;
use Symfony\Component\Routing\Attribute\Route;

final class VisitsController
{
    #[Route('/visits')]
    public function __invoke(Request $request): JsonResponse
    {
        $session = $request->getSession();
        $session->set('visits', $session->get('visits', 0) + 1);

        return new JsonResponse(['visits' => $session->get('visits')]);
    }
}
```

```sh
curl -c jar -b jar localhost:8080/visits    # {"visits":1}
curl -c jar -b jar localhost:8080/visits    # {"visits":2}
```

Two things differ from PHP's own sessions. An id that the store does not
know is never taken over from a cookie. And a session is stored with
`serialize()`, not in PHP's session format, so the sessions an app wrote
under PHP-FPM start empty here: moving an app over signs its visitors out
once.

An app without the bundle (no Flex, and no line in `config/bundles.php`)
that has sessions is served in isolated mode, and the log says so.

### Isolated mode

```sh
APP_RUNTIME_OPTIONS='{"concurrency":"isolated","threads":16}' cairo serve public/index.php
```

A thread then serves one request at a time, as a worker of FrankenPHP or
RoadRunner does, and `threads` is how many requests run at once. It is for
an app whose code is not safe side by side (request state in statics, a
library that keeps it there); sessions are PHP's own there.

## 5. When you need more: a server.php

The runtime covers the common case. For metrics and health probes, a gRPC
server next to the app, middleware, or a response cache on some routes,
write a `server.php` that serves the kernel itself:

```php
<?php // server.php
use App\Kernel;
use Cairo\{App, Middleware};
use Symfony\Component\Dotenv\Dotenv;

require __DIR__ . '/vendor/autoload.php';
(new Dotenv())->bootEnv(__DIR__ . '/.env');

$kernel = new Kernel($_SERVER['APP_ENV'], (bool) $_SERVER['APP_DEBUG']);

$app = (new App())->concurrency('isolated');

$http = $app->http(':8080');
$http->use(Middleware::requestId())->use(Middleware::timeout(30));
$http->publicDir(__DIR__ . '/public');
$http->fallback($kernel);                   // every other path goes to Symfony

$app->http('127.0.0.1:9100')->metrics()->health();   // for the monitoring only

return $app;
```

```sh
cairo serve server.php
```

`fallback()` takes the kernel as it is: Cairo builds the HttpFoundation
request, runs the kernel, sends the response (streamed responses as they
are written) and calls `terminate()` afterwards.

## Where to go next

- Put it in a container: [Docker](docker.md); and in front of real
  traffic: [Ship it](production.md).
- The details: [Frameworks](frameworks.md),
  [Isolated mode](isolated-mode.md),
  [cairophp/symfony-runtime](https://github.com/cairophp/symfony-runtime).
- Working with a coding agent: `cairo skills publish --symfony` gives it
  what it needs to know about Cairo and the Symfony runtime
  ([Command line](command-line.md#cairo-skills-publish)).

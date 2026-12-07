# Your first app: a JSON API in ten minutes

You will install Cairo, write a `server.php` with three routes, and see the
idea that sets Cairo apart: fifty requests that each wait a second finish in
one second, on one PHP thread. Then you will make the server reload as you
edit, and give every request a deadline.

**You need:** a Linux machine (amd64 or arm64), or Docker on macOS and
Windows, and `curl`. No PHP, no web server: Cairo has both inside.

## 1. Install the binary

```sh
curl -fsSL https://raw.githubusercontent.com/cairophp/cairo/main/install.sh | bash
cairo version
```

The script downloads the release for your machine, checks it against the
release's checksums and puts `cairo` in `/usr/local/bin`. The binary holds
PHP 8.6 with opcache and the common extensions (`cairo php -m` lists them).
For another PHP, run the script with `CAIRO_PHP=8.4`; see
[Install](install.md) for every option.

On macOS or Windows, run each `cairo` command of this guide in the official
image instead, from the directory of your app:

```sh
docker run --rm -it -p 8080:8080 -v "$PWD":/app ghcr.io/cairophp/cairo:0.15 serve server.php
```

## 2. A server in one file

Make a directory for the app and write `server.php` in it:

```php
<?php // server.php
use Cairo\App;
use Cairo\Http\{Request, Response};

$app = new App();

$http = $app->http(':8080');
$http->get('/', fn (): Response => Response::text("Hello from Cairo\n"));
$http->get('/hello/{name}', fn (Request $req): Response => Response::json([
    'hello' => $req->param('name'),
]));

return $app;
```

Start it:

```sh
cairo serve server.php
```

```
level=INFO msg="php threads started" request_threads=4 offload_threads=4
level=INFO msg="http server listening" addr=0.0.0.0:8080 routes=2 tls=false
```

And ask it, from another terminal:

```sh
curl localhost:8080/
curl localhost:8080/hello/Ada       # {"hello":"Ada"}
```

What happened: `cairo serve` ran `server.php` once to learn what you
declared. `http()` and `get()` did not serve anything themselves; they
described a server, and Go built it: the listener on port 8080 and a router
with two routes. Then Go started the PHP threads (one per CPU core), each
of which ran `server.php` again to have its own copy of your handlers.
Each request goes to one of them and runs your closure there.

A path no route has gets a 404 from Go, and PHP never sees it.

## 3. Read a request, answer with a status

Add a route that takes JSON. `$req->json()` decodes the body and throws a
`JsonException` when it is not JSON, which you turn into a 400; any
exception you leave uncaught becomes a 500, and its trace goes to the log,
never to the client.

```php
<?php // server.php
use Cairo\App;
use Cairo\Http\{Request, Response};

$app = new App();

$http = $app->http(':8080');
$http->get('/', fn (): Response => Response::text("Hello from Cairo\n"));
$http->get('/hello/{name}', fn (Request $req): Response => Response::json([
    'hello' => $req->param('name'),
]));

$http->post('/greetings', function (Request $req): Response {
    try {
        $input = $req->json();
    } catch (JsonException) {
        return Response::json(['error' => 'the body is not JSON'], 400);
    }
    $name = trim((string) ($input['name'] ?? ''));
    if ($name === '' || strlen($name) > 50) {
        return Response::json(['error' => 'name: 1 to 50 characters'], 422);
    }
    return Response::json(['greeting' => "Hello, $name!"], 201);
});

return $app;
```

Stop the server with Ctrl+C and start it again, then:

```sh
curl -i localhost:8080/greetings -d '{"name":"Ada"}'      # 201 {"greeting":"Hello, Ada!"}
curl -i localhost:8080/greetings -d 'not json'            # 400
curl -i localhost:8080/greetings -d '{"name":""}'         # 422
```

`Request` also has `query()`, `header()`, `form()`, `file()` and `body()`,
and `Response` has `text()`, `html()`, `json()` and a constructor for any
status and headers: `new Response(204)`, or
`new Response(302, ['Location' => '/'])`.

## 4. One thread, fifty requests that wait

This is what Cairo is for. Add a route that waits a second, as a request
waits on a database or another service, and give the server a single PHP
thread so that you can see what happens:

```php
<?php // server.php
use Cairo\App;
use Cairo\Http\{Request, Response};

$app = new App();
$app->threads(1);                        // one PHP thread, to see the effect

$http = $app->http(':8080');
$http->get('/', fn (): Response => Response::text("Hello from Cairo\n"));
$http->get('/hello/{name}', fn (Request $req): Response => Response::json([
    'hello' => $req->param('name'),
]));

$http->post('/greetings', function (Request $req): Response {
    try {
        $input = $req->json();
    } catch (JsonException) {
        return Response::json(['error' => 'the body is not JSON'], 400);
    }
    $name = trim((string) ($input['name'] ?? ''));
    if ($name === '' || strlen($name) > 50) {
        return Response::json(['error' => 'name: 1 to 50 characters'], 422);
    }
    return Response::json(['greeting' => "Hello, $name!"], 201);
});

$http->get('/slow', function (): Response {
    sleep(1);                            // PHP's own sleep()
    return Response::json(['waited' => 1]);
});

return $app;
```

Restart, and send fifty requests at once:

```sh
time (seq 50 | xargs -P 50 -I{} curl -s -o /dev/null localhost:8080/slow)
```

```
real    0m1.03s
```

Under PHP-FPM, fifty requests that each sleep a second on one worker take
fifty seconds. Here each request runs in a PHP fiber of its own, and
`sleep()` suspends only its fiber: the thread runs the next request
meanwhile. The same holds for the waits your code really has: PDO queries
on MySQL and PostgreSQL, curl, sockets, `file_get_contents('https://...')`
and the `Cairo\` clients. You write ordinary blocking PHP, and the waits
overlap.

That is also the rule this mode asks you to keep: **requests on a thread
run side by side, so keep request state on the request**, in local
variables, the `Request` and the `Context`, never in a static property or a
global. [Which mode does my app need?](choose-a-mode.md) covers apps that
cannot keep it.

Remove the `threads(1)` line when you are done: by default Cairo starts one
PHP thread per CPU core.

## 5. Reload as you edit

Restarting by hand gets old. Start the server with `--watch`:

```sh
cairo serve server.php --watch
```

Change the text of the `/` route, save, and ask again: the answer is the new
one, and nothing was restarted. Cairo looks at the PHP files under the
server file's directory every 250 ms and replaces its PHP threads with
fresh ones when one changes; a request that is running finishes with the
old code. A change of the declaration itself (a new route) makes it
restart in place. [Reloading the code](reload.md) has the details,
including the signal for production deploys.

## 6. A deadline for every request

A request that hangs should end. Middleware runs in Go before PHP, and
`Middleware::timeout()` gives every request a deadline:

```php
<?php // server.php
use Cairo\App;
use Cairo\Http\{Request, Response};
use Cairo\Middleware;

$app = new App();

$http = $app->http(':8080');
$http->use(Middleware::timeout(2));     // seconds; past it the client gets 504

$http->get('/', fn (): Response => Response::text("Hello from Cairo\n"));
$http->get('/hello/{name}', fn (Request $req): Response => Response::json([
    'hello' => $req->param('name'),
]));

$http->post('/greetings', function (Request $req): Response {
    try {
        $input = $req->json();
    } catch (JsonException) {
        return Response::json(['error' => 'the body is not JSON'], 400);
    }
    $name = trim((string) ($input['name'] ?? ''));
    if ($name === '' || strlen($name) > 50) {
        return Response::json(['error' => 'name: 1 to 50 characters'], 422);
    }
    return Response::json(['greeting' => "Hello, $name!"], 201);
});

$http->get('/slow', function (): Response {
    sleep(1);
    return Response::json(['waited' => 1]);
});

$http->get('/stuck', function (): Response {
    while (true) {
    }
});

return $app;
```

```sh
curl -i localhost:8080/stuck      # 504 Gateway Timeout, after 2 seconds
curl localhost:8080/slow          # still fine: 1 second is within the deadline
```

The deadline stops a request that waits, and also one that never waits,
like the loop above: Cairo interrupts the PHP thread, and only that request
stops. The other requests on the thread go on.

## What you built, and where to go next

A JSON API that validates its input, holds many waiting requests on one
thread, reloads while you edit and stops requests that run too long. All of
it in one file and one binary.

- Put a database behind it: [A REST API on PostgreSQL](rest-api.md).
- Check that your code fits fiber mode, or pick another:
  [Which mode does my app need?](choose-a-mode.md)
- Run the work of a request in parallel:
  [Call several services at once](parallel-calls.md).
- Everything a server can declare: [HTTP server](http-server.md),
  [Middleware](middleware.md), and the [PHP API](api.md).

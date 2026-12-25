# HTTP servers

Everything here is declared in `server.php` on an `Http\Server` from
`$app->http(':8080')`. Several servers (ports) per app are fine. Listen on
`:8080` (all interfaces) in containers, not `127.0.0.1`.

## Routes

```php
use Cairo\Context;
use Cairo\Http\{Request, Response};

$http = $app->http(':8080');
$http->get('/', fn (): Response => Response::text("home\n"));       // see the trap below
$http->get('/users/{id}', fn (Request $r): Response => Response::json(['id' => $r->param('id')]));
$http->post('/users', [UserController::class, 'store']);           // instantiated once per thread
$http->put('/files/{path...}', $handler);                            // {x...} = rest of the path
$http->route('OPTIONS', '/x', $handler);
$http->fallback($handler);                                           // anything unmatched, any method
```

- Patterns are Go's `net/http` patterns: `{name}` is one segment,
  `{name...}` the rest of the path, `/{$}` the root alone.
- **Trap: `GET /` matches every GET path no other route matches.** Write
  the root as `/{$}` when you also have `fallback()` or want 404s.
- An unmatched path is a 404 from Go; PHP never runs.
- Handlers get `(Request $req, Context $ctx)`. Return a `Response`. A
  returned string becomes a text answer (`Response::text()`), anything
  else that is not a `Response` is JSON-encoded (`Response::json()`).
- An uncaught exception becomes `500 Internal Server Error` and goes to the
  log, never to the client. An uncaught `Context\DeadlineExceeded` becomes
  `504`; `Context\Canceled` (client left) `499`.
- `[Class::class, 'method']` and an invokable class-string are created with
  `new Class()` once per thread: no constructor arguments, no request state.
- Framework objects are accepted as handlers and as `fallback()`: a PSR-15
  `RequestHandlerInterface`, a Symfony `HttpKernelInterface`, a Laravel HTTP
  kernel. Serve Laravel and Symfony through their packages all the same,
  which keep requests apart: see [frameworks.md](frameworks.md).

### Paths and parameters

- `$req->path()` and `$req->param()` are decoded; `REQUEST_URI` (isolated,
  classic, framework requests) is as the client wrote it.
- A one-segment parameter never contains `/` and is never `.` or `..`
  (Go answers 404, `%2F` and `%2E%2E` included),
  so `__DIR__ . '/files/' . $req->param('name')` stays inside the folder.
  A `{name...}` parameter can hold slashes: check it with `realpath()`
  against the root, or use `static()`.
- A path with a control character (`%00`, `%0A`) gets 400.

## Request

`method()`, `path()`, `param($name)`, `query($name)`, `header($name)`,
`protocol()`, `secure()`, `body()`, `json()` (throws `JsonException`),
`form()` (urlencoded and multipart, PHP bracket rules), `file($field)`
(`?UploadedFile`), `files()`, `read($max)` (only with `streamBody()`),
`earlyHints($headers)`.

- Only `query($name)` exists, one key at a time; there is no "all query
  params" method. Validate every value: types, lengths, ranges.
- Header names reach PHP only if made of letters, digits and `-`
  (`X_Forwarded_For` is dropped). `Proxy` never reaches PHP.
- **There is no host accessor up to 0.19:** `$req->header('Host')` is null.
  The host is in `HTTP_HOST`/`SERVER_NAME` in isolated and classic mode and
  in framework requests.
- `secure()` is false behind a proxy that ends TLS: read the proxy's header.

`UploadedFile`: readonly `field`, `name` (client file name, no directories),
`type`, `size`, `path`, `error` (`UPLOAD_ERR_*`); `ok()`, `contents()`,
`moveTo($target)`. Temporary files are deleted after the request unless
moved. `move_uploaded_file()` works during the request that uploaded it.
Both move an upload from wherever the server keeps it, whatever
`open_basedir` says of that folder (the target must be inside the setting);
`contents()` reads under the setting, so move the file first there.

## Response

```php
Response::text('hi');                    Response::html($page, 404);
Response::json($data, 201);              new Response(204);
new Response(302, ['Location' => '/']);  new Response(200, ['Content-Type' => 'image/jpeg'], $bytes);
Response::stream($writer, 200, $headers);
Response::events($source);               Response::eventsFrom(['news']);
Response::file($path, $headers);         Response::websocket($handler);
```

## Middleware (runs in Go, before PHP)

```php
use Cairo\Middleware;

$http->use(Middleware::requestId())      // keeps/creates X-Request-Id; $ctx->value('request_id')
     ->use(Middleware::accessLog())      // one log line per request (~6 µs)
     ->use(Middleware::maxBody(1 << 20)) // 413 above 1 MiB (HTTP only)
     ->use(Middleware::timeout(30));     // deadline; 504 past it, even for CPU loops
```

Order is declaration order. CORS and rate limiting are not Cairo's: do them
in the proxy or the framework. Values middleware attaches are read with
`$ctx->value()`, not `Context::get()`.

## Limits

```php
$http->timeouts(read: 30, write: 60, header: 10, idle: 120);   // seconds, 0 = none
$http->maxBodies(512 << 20);                                  // bytes of bodies held at once (default 256 MiB)
```

- `header` (10) and `idle` (120) are on by default (slowloris safe).
- With no `write` timeout each single write still has 60 s; a stalled
  reader is dropped.
- A body has 60 s to arrive (or `read`, if shorter), unless `streamBody()`.
- Over `maxBodies()` the request gets `503` with `Retry-After: 1`.
- Body and form limits are `php.ini`'s, read once at start:
  `post_max_size` (8M), `upload_max_filesize` (2M), `max_file_uploads`,
  `max_input_vars`, `max_multipart_body_parts`, `upload_tmp_dir`. Raise them
  in a `php.ini` given with `--php-ini`.

## Files Go serves (no PHP)

```php
$http->publicDir(__DIR__ . '/public');            // document root; other paths go to routes/fallback
$http->static('/assets', __DIR__ . '/assets');   // prefix; 404 for anything else under it
$http->sendfile(__DIR__ . '/storage/exports');    // lets an answer name a file
$http->get('/invoices/{id}', fn (Request $r): Response =>
    Response::file(invoicePath($r), ['Content-Disposition' => 'attachment; filename="invoice.pdf"']));
```

- Never served: PHP sources (`.php`, `.phtml`, `.phar`, `.inc`, `config.php.bak`,
  ...), hidden files (`.env`, `.git`) except a top-level `.well-known`, paths
  leaving the directory (symlinks included). No directory listings.
- `Response::file()` needs its file under a `sendfile()` directory, else
  404. Go sends it with ranges and `If-Modified-Since`; the thread is free.
  `X-Sendfile` works too, and `sendfile($dir, '/protected')` maps nginx's
  `X-Accel-Redirect`. Symfony/Laravel file responses use it after
  `BinaryFileResponse::trustXSendfileTypeHeader()`.

## Response cache

```php
$http->get('/products', $list)->cache(ttl: 5, staleWhileRevalidate: 30, vary: ['Accept-Language'], tags: ['products']);
Cairo\Cache::purge('products');          // after writes, from any handler
```

`cache()` and `noTimeout()`/`streamBody()` apply to the route declared just
before. Only GET 200s without `Set-Cookie`/`private`/`no-store`/`no-cache`
are stored; requests with `Authorization` or `Cookie` bypass unless `vary`
names that header; 64 MiB per server, 1 MiB per response; identical
concurrent misses make one PHP call. A cached route cannot stream.

## Compression

```php
$http->compress();   // zstd or gzip per request; Brotli for cached answers
$http->compress(encodings: ['zstd', 'br', 'gzip'], minBytes: 2048,
                types: ['text/*', 'application/json'], levels: ['zstd' => 3, 'br' => 4, 'gzip' => 6]);
```

Go compresses routes, files, streams (piece by piece) and classic scripts
(`cairo serve dir/ --compress`). Skipped: bodies under 1 KiB, non-text
types, Server-Sent Events, ranges, answers with their own
`Content-Encoding` or `no-transform`, WebSockets. Never compress in PHP.
A page with a secret (a CSRF token, account data) next to text the client
chose leaks through its compressed size (BREACH): send
`Cache-Control: no-transform` on it, or turn on
`compress(skipPrivate: true)` (cairo.yml `skip_private: true`), which leaves
every `private` or `no-store` answer to a request with a cookie or an
`Authorization` header uncompressed.

## Streaming

```php
use Cairo\Http\{Stream, Events};

$http->get('/export', fn (): Response => Response::stream(function (Stream $out): void {
    foreach (rows() as $row) {
        $out->write(json_encode($row) . "\n");      // waits only behind a slow client
    }
}, headers: ['Content-Type' => 'application/x-ndjson']))->noTimeout();

$http->get('/events', fn (Request $req): Response => Response::events(function (Events $e) use ($req): void {
    $last = (int) ($req->header('Last-Event-ID') ?? 0);
    while (true) {
        foreach (newsSince($last) as $item) {
            $e->send(json_encode($item), event: 'news', id: (string) ($last = $item['id']));
        }
        $e->comment();                 // keep proxies from closing it
        Cairo\sleep(15);               // throws Context\Canceled when the client leaves
    }
}))->noTimeout();
```

- A client that leaves ends the handler (`Context\Canceled` at the next
  `write()`/wait). An error after the head cuts the connection.
- Each open stream is a fiber (~22 KB PHP memory). Thousands per thread
  need `memory_limit` room (128M ≈ 5,700 streams); `maxInFlight()` caps
  them. A server stopping refuses the next `write()`, so let quiet streams
  send a comment periodically.
- `->streamBody()` gives the handler the body as it arrives
  (`$req->read()` returns pieces, `null` at the end); `body()` is then
  empty and `post_max_size` does not apply.
- In isolated mode `echo` + `flush()` streams; `fastcgi_finish_request()`
  ends the answer and code runs on. In fiber mode, work after the answer
  goes in `Context::defer()`.

## WebSockets and topics

```php
use Cairo\Http\{Topic, WebSocket};

$http->get('/chat/{room}', function (Request $req): Response {
    $user = userOf($req);                              // authorize before the handshake
    if ($user === null) {
        return Response::text('sign in first', 401);
    }
    $room = 'room.' . $req->param('room');
    return Response::websocket(function (WebSocket $ws) use ($room, $user): void {
        $ws->subscribe($room);                          // Go delivers publishes, no fiber needed
        while (($msg = $ws->receive()) !== null) {      // null: client closed
            Topic::publish($room, json_encode(['from' => $user->name, 'text' => $msg->data]));
        }
    }, origins: ['app.example.com'], maxMessage: 65536, ping: 30.0);
})->noTimeout();

$http->get('/feed', fn (): Response => Response::eventsFrom(['news']))->noTimeout(); // SSE served by Go
```

- Cross-site `Origin` is refused (403) unless listed in `origins`; clients
  without `Origin` (non-browsers) pass, so check their token.
- `send()` text must be UTF-8 (use `binary: true` otherwise). A client's
  non-UTF-8 text closes the socket with 1007.
- `Topic::publish()` reaches subscribers of this process only; nothing is
  stored. A listener whose queue (64) is full is dropped.
- On server stop sockets close with 1001.

## Mercure hub (`/.well-known/mercure`)

```php
$key = getenv('MERCURE_KEY');
$http->mercure()->publicUrls(['https://example.com'])
     ->issuer('https://example.com', publisher: $key, subscriber: $key)
     ->anonymous();
mercure_publish("https://example.com/books/{$id}", json_encode($book), private: false);
```

The hub is AGPL-3.0 (in the release binaries and image). Builder-made
binaries leave it out unless `--mercure`.

## HTTPS and HTTP/2

```php
$http = $app->http(':443');
$http->tls('/certs/fullchain.pem', '/certs/privkey.pem');                  // re-read on change
// or
$http->autoTls(['example.com'], '/var/lib/cairo/certs', email: 'ops@example.com')
     ->redirectHttp(':80');                                                 // 308 to https
$app->http(':8080')->h2c();                                                 // HTTP/2 cleartext behind an LB
```

TLS 1.2 minimum; HTTP/2 automatic with TLS. `autoTls()` accepts Let's
Encrypt's terms, needs the domains to resolve to the machine and a
persistent cert directory (a volume in containers). Behind a TLS-ending load
balancer use plain HTTP and read the proxy's headers.

## Monitoring endpoints (Go answers)

```php
$app->http('127.0.0.1:9100')->metrics('/metrics')->health('/healthz', '/readyz');
$app->tracing(service: 'orders', endpoint: 'http://otel-collector:4318', sample: 0.1);
```

Metrics are only collected once `metrics()` is declared. `/readyz` is 503
from the moment of a stop signal; `cairo serve --drain 5s` keeps serving
meanwhile. Tracing continues incoming `traceparent`; pass
`$ctx->value('traceparent')` on outgoing curl calls; `Grpc\Client` does it
itself. Keep these endpoints off the public port.

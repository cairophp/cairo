# Ship it: Docker, HTTPS and limits

Your app works on your machine. This guide takes it to a server that faces
the internet: an image, HTTPS with automatic certificates, the limits that
protect it from slow and greedy clients, threads sized to the work,
deploys that drop no request, and a short checklist. It uses the
[first app](first-app.md), but every step applies to any `server.php`.

**You need:** Docker on your machine, and for HTTPS a server with a public
IP and a domain name pointing at it.

## 1. An image

```dockerfile
# Dockerfile
FROM ghcr.io/cairophp/cairo:0.21
COPY --chown=cairo:cairo . /app
```

```sh
docker build -t my-app .
docker run --rm -p 8080:8080 my-app
```

The image is the release's static binary on Alpine. It runs your `server.php`
in `/app`, as the user `cairo` (uid 1000), not root. `server.php` must listen
on all interfaces (`':8080'`, not `'127.0.0.1:8080'`), or the published port
reaches nothing.

With Composer dependencies, install them in a build stage, so the image
gets `vendor/` and no Composer:

```dockerfile
FROM composer:2 AS vendor
WORKDIR /app
COPY composer.json composer.lock ./
RUN composer install --no-dev --no-scripts --prefer-dist --optimize-autoloader

FROM ghcr.io/cairophp/cairo:0.21
COPY --chown=cairo:cairo . /app
COPY --from=vendor --chown=cairo:cairo /app/vendor /app/vendor
```

Pin the minor version (`0.21`): before 1.0 a minor release may change the
PHP API ([Stability](stability.md)). An app that needs a PHP extension
the binary lacks (phpredis, imagick, mongodb) builds on the native image
instead: [Adding PHP extensions](extensions.md).

## 2. HTTPS with automatic certificates

Cairo gets and renews Let's Encrypt certificates itself. Declare the
domains and a directory to keep them in:

```php
<?php // server.php
use Cairo\Http\{Request, Response, Server};
use Cairo\Middleware;
use function Cairo\go;

$http = new Server(':443');
$http->autoTls(['example.com', 'www.example.com'], '/var/lib/cairo/certs', email: 'ops@example.com')
     ->redirectHttp(':80')                              // http:// answers with a redirect to https://
     ->timeouts(read: 30, write: 60, header: 10, idle: 120)
     ->maxBodies(256 << 20)
     ->use(Middleware::requestId())
     ->use(Middleware::accessLog())
     ->use(Middleware::timeout(30));

$http->get('/', fn (): Response => Response::text("Hello from Cairo\n"));

$ops = new Server('127.0.0.1:9100');
$ops->metrics()->health();      // for monitoring, never public

go(fn () => $ops->serve());
$http->serve();
```

```dockerfile
# Dockerfile
FROM ghcr.io/cairophp/cairo:0.21
USER root
RUN mkdir -p /var/lib/cairo/certs && chown cairo:cairo /var/lib/cairo/certs
COPY --chown=cairo:cairo . /app
```

```sh
docker run -d --name app -p 80:80 -p 443:443 -v certs:/var/lib/cairo/certs my-app
```

Ports below 1024 need root in a container, hence `USER root`. The volume
keeps the certificates across deploys, so a restart does not ask Let's
Encrypt again (it limits how often you may). HTTP/2 is on for HTTPS by
default. With certificates of your own, use `tls($cert, $key)` instead;
the files are read again when they change. Behind a load balancer or proxy
that ends TLS, keep `':8080'` and plain HTTP, and read the client's address
and scheme from the headers your proxy sets. See [HTTPS and HTTP/2](https.md).

## 3. The limits that protect you

Go's server stands between the internet and your PHP. Its limits are what
keep a few bad clients from taking all of it:

| Setting | What it stops | Set it to |
|---|---|---|
| `timeouts(header: 10)` | a client that sends its headers a byte at a time (slowloris) | on by default |
| `timeouts(idle: 120)` | connections opened and left | on by default |
| `timeouts(read: 30)` | a body that never ends | the longest upload you accept |
| `timeouts(write: 60)` | a client that never reads the answer | the largest download's time |
| `Middleware::timeout(30)` | a request that runs or waits too long | your slowest page, plus margin; the client gets 504 |
| `post_max_size`, `upload_max_filesize` in `php.ini` | large bodies and uploads (8 MB and 2 MB by default) | what your forms need |
| `maxBodies(256 << 20)` | many large bodies at once eating the memory | what the machine can spare |

Routes that stream (Server-Sent Events, WebSockets) take `->noTimeout()`.
Raise the body limits in a `php.ini` of your own: copy it into the image
and start with `serve server.php --php-ini /app/php.ini`, or set `PHPRC`.
Everything about bodies, paths and headers that reaches PHP:
[HTTP server](http-server.md).

## 4. How many threads

`Config::threads()` (or `--threads`) is the number of PHP request threads;
the default is one per CPU that the process may use. In a container with a
CPU limit that is the limit, not the host's CPUs
([Docker](docker.md)).

- **Fiber mode**: one thread holds many requests, so threads follow the
  CPU, not the traffic. The default is right; a little more (1.5 per core)
  can help when some requests compute in long stretches.
- **Isolated and classic mode**: a thread runs one request at a time, so
  threads are how many requests run at once. Requests that wait on the
  database use no CPU, so start at about 4 per core and watch the slowest
  requests (the p99 of the metrics) as you raise it.

`Config::offloadThreads()` is for `offload()` jobs, as many as the request
threads by default. By default an offload thread loads your app when its first
job comes, so an app without `offload()` pays nothing for them, and the first
job on each thread waits for the app's boot there. Name a number and they load
the app as the server starts, as the request threads do. Each request has its
own `memory_limit`, and in fiber mode a thread runs many at a time. Requests
wait before they fill the machine: once the PHP threads have three quarters of
the container's memory together ([When memory is almost
full](overload.md#when-memory-is-almost-full)). So give the container a
memory limit, and Cairo keeps to it. In isolated and classic mode a thread has
one request at a time, and the machine needs about threads times
`memory_limit` at the worst.

Recycle threads if your app or an extension leaks memory:

```php
Config::maxRequests(10_000);
Config::maxMemory('256M');
```

A thread past a limit is replaced by a fresh one after its requests end;
none is cut. [Thread supervision](supervision.md) covers what happens on
a fatal error and how the server stops.

## 5. Deploys that drop nothing

New code: build a new image and replace the container. On `SIGTERM`
(`docker stop`), Cairo stops taking connections and waits for the requests
in flight, 30 seconds by default (`--grace`). With a load balancer in
front, tell it first:

```sh
docker run ... my-app serve server.php --drain 5s
```

For 5 seconds the readiness probe (`/readyz` on the monitoring port)
answers 503 while requests are still served, so the balancer stops sending
before the connections close. Give the container a stop timeout longer
than `--drain` plus `--grace`.

On a server you update in place, the reload signal swaps the code without
a restart: `kill -USR1 <pid>`. Each thread is replaced by one with the new
code, one quarter at a time, and code that fails to load replaces nothing.
See [Reloading the code](reload.md).

## 6. The checklist

- [ ] The image is pinned to a minor version, and runs as `cairo`.
- [ ] HTTPS: `autoTls()` or `tls()`, or TLS ended by your proxy.
- [ ] `Middleware::timeout()` on every server; `noTimeout()` only on
      streams.
- [ ] `php.ini` body limits fit your forms; `maxBodies()` fits the memory.
- [ ] `metrics()` and `health()` on a private address, never the public
      port.
- [ ] gRPC: `->reflection()` only where the API is not public; `tls()` on
      a public port.
- [ ] `opcache` stays on (it is, in the image), and `display_errors` off
      (errors go to the log, never to clients).
- [ ] Secrets come from the environment, not from files in the image.
- [ ] A supervisor restarts the process: Docker's `--restart`,
      Kubernetes, systemd. One process holds many threads, and a crash in
      a C extension takes them all.
- [ ] Logs: Cairo writes structured lines to stderr; collect them.

## Where to go next

- See what it does in production: [Watch it](observe.md).
- The details: [Docker](docker.md), [HTTPS and HTTP/2](https.md),
  [HTTP server](http-server.md), [Thread supervision](supervision.md),
  [Reloading the code](reload.md).

# Keep a C extension from blocking

PDO, curl, PHP's streams and `sleep()` wait on the fiber in every Cairo
build: while one request waits, the others on its thread run. A C extension
that opens its own sockets (ext-sockets, memcached, amqp, the MongoDB
driver) waits in its own C code, and that wait holds the whole thread
unless the extension is on Cairo's list. Cairo lists
[the ones it has measured](nonblocking.md#extensions-that-are-listed-once-they-are-loaded)
by itself once they are loaded. An extension it does not know, one of your
company's for instance, is yours to list. Here ext-sockets plays that part:
you will see it block, find it with the blocking detector, and fix it with
one line, first the safe way and then the fast ways.

**You need:** Cairo ([Your first app](first-app.md) installs it) and
Python 3, for a small service to talk to. The `sockets` extension is in the
binary.

## 1. A service that answers slowly

A stock service with a line protocol: you send `STOCK A1`, it answers
`A1 7` after half a second.

```python
# stockd.py: a slow line protocol, "STOCK <sku>" -> "<sku> <units>" after half a second
import asyncio

async def serve(reader, writer):
    while line := await reader.readline():
        sku = line.decode().split()[-1]
        await asyncio.sleep(0.5)
        writer.write(f"{sku} 7\n".encode())
        await writer.drain()
    writer.close()

async def main():
    server = await asyncio.start_server(serve, '127.0.0.1', 7000)
    async with server:
        await server.serve_forever()

asyncio.run(main())
```

```sh
python3 stockd.py &
```

## 2. The app, which blocks

```php
<?php // server.php
use Cairo\App;
use Cairo\Http\{Request, Response};

/** Asks the stock service for one SKU over its line protocol. */
function stock(string $sku): string
{
    $socket = socket_create(AF_INET, SOCK_STREAM, SOL_TCP);
    socket_set_option($socket, SOL_SOCKET, SO_RCVTIMEO, ['sec' => 2, 'usec' => 0]);
    if (!@socket_connect($socket, '127.0.0.1', 7000)) {
        throw new RuntimeException('stock service unreachable');
    }
    socket_write($socket, "STOCK $sku\n");
    $line = socket_read($socket, 256, PHP_NORMAL_READ);
    socket_close($socket);
    return trim((string) $line);
}

$app = (new App())->threads(1)->detectBlocking(0.1)
    ->blocking(['sockets']);   // off Cairo's list, as an extension it does not know

$http = $app->http(':8080');
$http->get('/', fn (): Response => Response::text("ok\n"));
$http->get('/stock/{sku}', fn (Request $req): Response =>
    Response::text(stock($req->param('sku')) . "\n"));

return $app;
```

ext-sockets is on Cairo's list, and `blocking()` takes it off: its waits
hold the thread as those of an unknown extension do. One thread, so the
effect is plain. Send ten stock requests at once, and
one to `/` while they run:

```sh
cairo serve server.php
for i in $(seq 10); do curl -s localhost:8080/stock/A$i > /dev/null & done
curl -w '%{time_total}s\n' localhost:8080/
```

The ten take 5 seconds, one after another, and `/`, which needs a
millisecond, waits 4.9 seconds behind them. The detector says why:

```
level=WARN msg="a blocking call held the PHP thread" function=socket_read extension=sockets call=recv ms=501 hint="list the extension with $app->nonBlocking() to have its waits suspend only the fiber"
level=INFO msg="cairo: blocking: request 2 kept its PHP thread busy for 124ms; other requests on the thread waited. At:
  /app/server.php:14 in stock()
  /app/server.php:24 in {closure}()"
```

The first line names the function, its extension and the system call it
waited in. The second gives the line of your code. Run your test suite or
a load test with `detectBlocking()` on, and every such call shows up.

## 3. List the extension: taking turns

In place of the `blocking()` line:

```php
$app = (new App())->threads(1)->detectBlocking(0.1)
    ->nonBlocking(['sockets']);
```

The same requests: `/` now answers in under a millisecond, and the ten
still take 5 seconds. The wait in `socket_read()` suspends its fiber, so
the thread serves everything else, but the fibers of a thread take turns
inside the extension: one call into it at a time.

That is the safe default, right for any extension, even one you know
nothing about: the library sees one call at a time on a thread, exactly as
before, and a connection that requests share (a persistent handle, a
client in a singleton) keeps working.

## 4. Concurrent: each request with its own connection

Here every request opens a socket of its own, and ext-sockets keeps no
state of the thread across a wait. So the calls can overlap:

```php
$app = (new App())->threads(1)->detectBlocking(0.1)
    ->nonBlocking(['sockets'], concurrent: true);
```

The ten requests now take 0.52 seconds together, on one thread.

`concurrent: true` makes two things your responsibility:

- **Each fiber needs a connection of its own**: one per request, or one
  from a [pool](pools.md). Two fibers that wait on one socket fail with
  `socket is already in use by another fiber`. phpredis is the one client
  on PHP's streams that Cairo gives a gate by itself, so a shared `Redis`
  object is safe for single commands
  ([measured](extension-levels.md#phpredis-on-a-client-that-tasks-share)).
- **The extension must not hold a lock or state of the thread across a
  wait.** If you do not know, leave it taking turns.
  [Which level each extension can take](extension-levels.md) has the
  answer for the common ones: memcached, redis, amqp, mongodb, ldap, ssh2
  and more.

## 5. A gate for each connection: fast, and safe on a shared one

```php
$app = (new App())->threads(1)->detectBlocking(0.1)
    ->nonBlocking(['sockets'], perConnection: true);
```

The ten requests take about half a second here too. The fibers take turns
on each socket instead of in the whole extension, so requests with a socket
of their own overlap, and two fibers that use one socket each get their own
answer where `concurrent: true` fails. It asks one thing of the extension:
that it keeps nothing for the whole thread across a wait. Cairo sees for
itself [which of its objects are one connection](nonblocking.md#a-gate-for-each-connection).

This is the level ext-sockets has on Cairo's list. Take the line out, and
the `blocking()` line too, and the app behaves the same.

## 6. In your app

- An extension that Cairo lists needs nothing: it has the fastest level
  that was measured right.
- Turn on `detectBlocking()` in development and in load tests, read the
  `extension=` of each line, and list those extensions.
- Start each one taking turns. Move one to `perConnection: true` or
  `concurrent: true` when its connections are per request and you have
  [tested it](extension-levels.md#testing-an-extension-yourself).
- Functions of PHP's own that wait (`stream_select()`, `exec()`, `flock()`,
  `mail()`, DNS lookups) need no line: they are on the list already.
- An extension that is not in the binary (phpredis, imagick, mongodb)
  comes with the native image or a static build of your own:
  [Adding PHP extensions](extensions.md). One `nonBlocking()` list serves
  every build, since an extension that is not loaded is ignored.

## Where to go next

- The details: [Extensions and other waits without a hook](nonblocking.md),
  [Which level each extension can take](extension-levels.md),
  [Finding blocking code](blocking.md),
  [Blocking, in pictures](blocking-in-pictures.md).
- Find the rest of what slows a server: [Watch it](observe.md).

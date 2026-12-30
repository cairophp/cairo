# Runtime hooks

Cairo swaps the handlers of some blocking PHP functions so that, inside a
fiber of Cairo's (a request, a task, or the program itself), they suspend
only the fiber, and existing code needs no changes. Sleeps and socket waits
stay on the PHP thread, which keeps their timers and watches the sockets
itself, PostgreSQL's included; DNS, connects and TLS run in Go. Elsewhere
(offload threads, fibers your own code creates with `new Fiber`) the thread
waits, as under any PHP.

| Hook | Functions | Notes |
|---|---|---|
| `Hook::SLEEP` | `sleep()`, `usleep()`, `time_nanosleep()` | |
| `Hook::SOCKETS` | reads and writes on `tcp://` and `unix://` streams: mysqlnd (PDO MySQL, mysqli), Predis, phpredis, `fsockopen()`, `stream_socket_client()` | each PHP thread watches the sockets of its fibers in an epoll of its own; in isolated mode, where a thread has nothing else to run, it first polls the socket itself for up to 1 ms |
| `Hook::CONNECT` | connects on those streams, DNS included, and TLS handshakes | Go's dialer; falls back to PHP when a `bindto` option is set |
| `Hook::DNS` | `gethostbyname()`, `gethostbynamel()` | Go's resolver |
| `Hook::CURL` | `curl_exec()`, `curl_multi_select()` (Guzzle's multi handler) | libcurl still does the transfer; only its socket waits become waits of the fiber, so `curl_getinfo()`, `curl_error()` and callbacks are unchanged. Connections are kept alive per handle, and a new handle takes over those of a closed one on the same thread. `curl_multi_select()` sees descriptors above 1023 only with libcurl 8.8 or later (the static binary has it); with older libcurl it polls those every 100 ms |
| `Hook::PGSQL` | PDO `pgsql:` queries | libpq's waits; see [PostgreSQL](postgresql.md) |
| `Hook::EXTENSIONS` | `stream_select()`, child processes and their pipes and sockets, socket pairs, `flock()`, `fsync()`, the lookups of DNS records, `mail()`, System V semaphores and message queues, and the C extensions an app lists with `nonBlocking()` or Cairo lists itself | the C library's waiting calls, by the PHP function that runs; see [Extensions and other waits without a hook](nonblocking.md) |

| `Hook::LOADED` | the C extensions that Cairo lists once they are loaded: memcached, mongodb, amqp, ext-sockets and [the others](nonblocking.md#extensions-that-are-listed-once-they-are-loaded) | part of what `Hook::EXTENSIONS` does, so it needs that flag; without `Hook::LOADED` only the app's own `nonBlocking()` entries are listed |

**Illustration: Runtime hooks: PHP's own waits suspend only the fiber.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::hooks(Hook::ALL);          // the default

$http->get('/q', function () {
    $pdo = new PDO(DSN, USER, PASS);
    $pdo->query('SELECT SLEEP(1)');      // mysqlnd
    return Response::text('done');
});
```

1. First with `Hook::NONE`. Three requests arrive, and A starts its query.
2. mysqlnd waits for the server with the thread, so B and C cannot start: 20 such requests take 20 seconds.
3. A is answered after one second, and only then does B start.
4. Now with the hooks on, the default. The same three requests arrive.
5. Each query's socket wait becomes a wait of its fiber, parked on the thread's epoll, and the next request starts at once.
6. All three are answered after one second. With one thread, 50 such requests take about one second. The same goes for `sleep()`, curl, streams and PDO PostgreSQL.

```php
Config::hooks(Hook::ALL);    // the default; Hook::NONE turns them off
```

In [cairo.yml](configuration.md), from Cairo 0.21, a hook is off when the file
names it, and every other stays on:

```yaml
hooks:
  curl: false              # or `hooks: false` for none of them
```

A hooked call honours the request's deadline like `Cairo\sleep()` does.
Socket waits go through the epoll of their PHP thread, so a thousand waiting
queries hold no OS threads and no goroutines. With one PHP thread, 50 PDO queries running
`SELECT SLEEP(1)` finish in about 1 second (20 take 20 seconds with
`Hook::NONE`).

## A destructor that the garbage collector runs

An object in a cycle is freed by PHP's garbage collector, which runs its
destructor wherever the collection happens, in the middle of any request's
code. A wait in such a destructor (a `sleep()`, a read or a write of a stream,
a connect, a query) holds the thread until it is over, and ends at the
request's deadline: PHP gives the collector no way to let other fibers run
meanwhile before PHP 8.4, and from then on it runs the destructor in a fiber
of its own. A call there of an extension that [takes turns](nonblocking.md) is
made without waiting for its turn. Cairo's own waits (`await()`, a channel,
`Cairo\sleep()`) throw PHP's `FiberError` there before PHP 8.4, as
`Fiber::suspend()` does. Release what waits (a connection, a statement) where
the code is done with it, and leave nothing that waits to a destructor. From
0.21.

## A wait that the deadline ends closes its connection

When the request's deadline passes, its client leaves, or a
`Context::withTimeout()` runs out while a fiber waits in a read or a write
of a stream, the call throws the context's exception and Cairo closes the
connection. The server on the other end still answers what was asked, and
on a connection that stays open whoever reads next would take that answer
for their own: a client kept in a static, a persistent stream, a pool. The
stream's next use fails, as it does after the peer has closed it. Open a
new one for what follows. This is true of every connection a fiber waits
on: PHP's streams, MySQL and [PostgreSQL](postgresql.md), a socket of a
[listed extension](nonblocking.md) and a [`Cairo\Net`](net.md) connection.

A stream's own timeout (`stream_set_timeout()`, `default_socket_timeout`)
is not such an end. The call returns as under PHP and the stream stays
open.

## A PDO transaction ends with its request

Under PHP-FPM a request's connections close with it, and the database
rolls back a transaction that was still open. In fiber and isolated mode a
connection can outlive its request: the booted app of a framework keeps
it, a static does, a pool does. A transaction that a request began and
never ended would stay open on it, and the writes of the requests after it
would go into that transaction: they are answered `200` and never
committed, and its locks are held.

So Cairo ends a transaction with the request that began it:

- A transaction that `PDO::beginTransaction()` began and that is still open
  when its request ends is rolled back, whatever ended the request: code
  that threw between the begin and the commit, the deadline, a client that
  left. The log has a line for each (`a request ended with a PDO
  transaction open: rolled back`): it names a path of your code that
  leaves without `commit()` or `rollBack()`.
- `PDO::rollBack()` reaches the database after the request was canceled or
  has passed its deadline, where every other call that waits is refused.
  A rollback is what code does on its way out, and it has 5 seconds of its
  own. The `catch` of a framework's transaction helper works as it does
  under PHP-FPM.

This holds for every PDO driver, and for the tasks of a request (`async()`)
as for the request itself. Where no request is what ends the code, what
does end it ends its transactions:

- An [`offload()`](concurrency.md) job runs on a thread that runs the jobs of
  every request. A transaction that a job left open on a connection its
  thread keeps is rolled back when the job ends (`an offload job ended
  with a PDO transaction open: rolled back`).
- A task that outlives its request, which one under
  [`withoutCancel()`](context.md#cleanup-after-the-context-has-ended) does,
  has its transactions for itself: the end of the request leaves them
  alone, and one that the task left open is rolled back when the task
  ends.

A connection that is back in its [`Cairo\Pool`](pools.md) is no longer its
last request's: the end of that request does not touch a transaction that
the next one began on it.

What it does not cover:

- A transaction begun with SQL (`$pdo->exec('BEGIN')`) is not seen. Use
  `beginTransaction()`.
- A framework that counts its open transactions itself (Laravel's
  connection does) is not told of a rollback it did not ask for. Where a
  request can leave a transaction open without the framework's own
  rollback, reset that connection between requests.
- If the deadline or the client's leaving ended the wait of a *query*
  inside the transaction, the connection was closed (the section above),
  and the database rolled back with it.

In [classic mode](classic.md) nothing changes: PHP ends the connections
with the request there, as under PHP-FPM.

## Persistent streams

A persistent stream (`pfsockopen()`, `STREAM_CLIENT_PERSISTENT`, the
`persistent` option of a client) is one stream for all requests of a PHP
thread, as under PHP: every request that opens the same address gets the
same connection. Under PHP-FPM one request has it at a time. In fiber mode
the requests of a thread overlap, so two of them can hold it at once, and
each would read what the server answers the other.

Cairo refuses that instead. While a fiber waits in a read or a write of a
persistent stream, a read or a write of another fiber throws a
`RuntimeException` (`persistent stream is in use by another fiber`). The
first fiber gets its own answer and the stream stays whole.

So a persistent stream fits isolated and classic mode, where a thread
serves one request at a time. In fiber mode give each request a connection
of its own, through a [pool](pools.md) where connecting is expensive.

A persistent PDO connection (`PDO::ATTR_PERSISTENT`, of every driver) is
one connection for all requests of a thread too, and Cairo hands it to one
PDO at a time. A PDO that is made while another one holds it, or connects
it, gets a connection of its own, which closes with that PDO; the next PDO
made after the persistent one is let go gets it again. Code that keeps one
PDO for the thread (in a static or a container) therefore holds the
persistent connection for good, and the other requests connect for
themselves: the database then has a connection for each request in flight,
as it would without `ATTR_PERSISTENT`, so its connection limit has to allow
for that. In fiber mode a [pool](pools.md) is the way to share a few
connections between many requests.

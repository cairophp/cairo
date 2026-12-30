# What waits without blocking the thread

In fiber mode a call that blocks the PHP thread stalls every request on
that thread. Cairo makes most waits suspend only their fiber, with no code
change. Know what is covered before you pick a library.

## Hooked by default (`Hook::ALL`)

| Flag | Covers |
|---|---|
| `Hook::SLEEP` | `sleep()`, `usleep()`, `time_nanosleep()` |
| `Hook::SOCKETS` | reads/writes on `tcp://`/`unix://` streams: PDO MySQL, mysqli (mysqlnd), Predis, phpredis, `fsockopen()`, `stream_socket_client()` |
| `Hook::CONNECT` | connects on those streams (Go's dialer, DNS included) and TLS handshakes |
| `Hook::DNS` | `gethostbyname()`, `gethostbynamel()` |
| `Hook::CURL` | `curl_exec()`, `curl_multi_select()` (Guzzle, Laravel's `Http`) |
| `Hook::PGSQL` | PDO `pgsql:` (libpq): queries, connects, COPY, LISTEN/`getNotify()` |
| `Hook::EXTENSIONS` | `stream_select()`, `exec()`/`shell_exec()`/`proc_open()` pipes and sockets, `stream_socket_pair()` streams, `proc_close()`, STDIN, terminals, named pipes and `pcntl_wait()`/`pcntl_waitpid()` (from {{version}}), `flock()`, `fsync()`, `dns_get_record()`, `mail()`, `popen()`/`pclose()`, System V semaphores/queues, and listed C extensions |
| `Hook::LOADED` | the measured C extensions below, with no line of yours |

Outgoing TLS (`https://` streams, `tls://`, `stream_socket_enable_crypto()`)
is done by Go and suspends only the fiber, also without ext/openssl.

`Config::hooks(Hook::ALL & ~Hook::LOADED)` keeps only your own list;
`Hook::NONE` turns all off (never in fiber mode).

## C extensions listed once they are loaded

| Level | Extensions |
|---|---|
| A gate for each connection | sockets, ftp, ldap, gearman, pecl_http, memcached, mongodb, redis (phpredis), ssh2, sqlsrv, odbc, amqp; PDO dblib, odbc, sqlsrv, firebird |
| Taking turns | imap, oci8, PDO oci (max 16 at once), snmp, grpc, smbclient, gnupg |
| Its waits for a lock only | SQLite, through PDO or sqlite3 (a gate for each connection; not with `cache=shared`) |

Reading, writing and syncing an SQLite file stays on the thread: it is disk
work. Not listed: dba. PDO MySQL and PostgreSQL use their own hooks.

## Listing other extensions

```php
use Cairo\Config;

Config::nonBlocking(['my_ext']);                                 // taking turns: always safe
Config::nonBlocking(['ftp'], perConnection: true);               // a gate per connection
Config::nonBlocking(['sockets'], concurrent: true, max: 16);     // all at once, at most 16
Config::nonBlocking(['sockets:socket_read'], concurrent: true);  // one function at its own level
Config::nonBlocking(['pdo:dblib']);                              // a PDO driver
Config::blocking(['memcached', 'pdo:odbc']);                     // take an entry off every list
```

In `cairo.yml` the same lists are `non_blocking:` and `blocking:`, and
`hooks:` turns a hook off ([config.md](config.md)); a list is in the file or
in code, not both.

| Level | Calls into the extension on one thread | Connections you need | Must know |
|---|---|---|---|
| taking turns (default entry) | one at a time; other requests still run | one per thread works | nothing |
| `perConnection: true` | parallel on separate connections | one per request in flight | it keeps nothing of the thread across a wait |
| `concurrent: true` | parallel | one per request in flight, never shared | no lock or thread state held across a wait |

Start with taking turns. Rule of thumb: time of one call × calls per
second per thread near or above 1 means a queue; then add threads or move
to `perConnection`/`concurrent` with a connection per request. A shared
connection under `concurrent: true` fails (`socket is already in use by
another fiber`) or freezes the thread.

An entry for an extension that is not loaded is ignored, so one list serves
every build.

## What changes for shared connections

With a listed extension, calls of two requests can interleave on a shared
client (a static Redis/Memcached client): each call gets its own answer,
but a multi-step sequence (a transaction, a pipeline, `MULTI`/`EXEC`) needs
a connection of its own, from a `Cairo\Pool`.

What is safe to share between fibers (two requests, or the `async()` tasks
of one request), for single calls:

| Client | Shared by fibers | Why |
|---|---|---|
| phpredis (`Redis`), memcached, mongodb, the others of the table above | yes | a gate for each connection: one fiber at a time on a client, with no line of yours |
| Predis, a raw `fsockopen()`/`stream_socket_client()` stream | no: `socket is already in use by another fiber` | PHP code on a stream has no gate; one client per fiber, or a `Cairo\Pool` |
| PDO MySQL/PostgreSQL, mysqli, pgsql | no: `Commands out of sync`, error 2014, or a hang until the deadline | one connection per fiber (`Cairo\Pool`), or list the driver (`nonBlocking(['pdo:mysql'])`) to make a shared one take turns |
| A curl handle | no: `easy handle already used in multi handle` | one handle per fiber |

Cairo 0.16.0 and older did not list phpredis: tasks that shared a `Redis`
object read each other's replies. Upgrade such a binary (its `App` has
`$app->nonBlocking(['redis'], perConnection: true)`). Never give phpredis
`concurrent: true` with a shared client.

A deadline or a client that leaves, during a wait, **closes that
connection**. Its next use fails; reconnect.

## Databases

- **MySQL/MariaDB**: PDO MySQL and mysqli, hooked. One connection per fiber
  (`Cairo\Pool`). `mysqlnd.collect_statistics` is off in a server
  (its counters take a process-wide lock under ZTS: +9% to +27% requests/s
  without them); leave it off.
- **PostgreSQL**: PHP's `pdo_pgsql` on libpq, hooked. New connections have
  `PDO::PGSQL_ATTR_DISABLE_PREPARES` on (one round trip per statement;
  placeholders are still parameters). Pass
  `[PDO::PGSQL_ATTR_DISABLE_PREPARES => false]` to keep server-side
  prepares. `pgsqlGetNotify(PDO::FETCH_ASSOC, 5000)` waits on the fiber.
  For connections that live across requests (a `Cairo\Pool`, a framework's
  connection, a persistent one), the option `'cairo.keep_statements' =>
  true` has the server prepare a statement at its fifth use and Cairo run
  it by name from then on, still one round trip, with no change to the
  code: the server stops parsing and planning the same SQL for every
  request. Off by default: behind a pooler it needs one that knows
  prepared statements (PgBouncer session mode, or transaction mode from
  1.21 with `max_prepared_statements`). Kept names are used only outside a
  transaction; 256 statements a connection; SQL with values written into
  its text is never kept, so use placeholders.
- **Transactions end with their request.** A transaction begun with
  `beginTransaction()` and still open when the request ends (exception,
  deadline, client left) is rolled back and logged
  (`a request ended with a PDO transaction open: rolled back`). Not seen:
  `exec('BEGIN')`. Frameworks that count transactions are not told. In
  classic mode PHP ends connections with the request anyway.
- **Persistent connections** (`pfsockopen()`, `PDO::ATTR_PERSISTENT`) are
  one per thread. In fiber mode a second fiber using a persistent stream
  while one waits gets `RuntimeException: persistent stream is in use by
  another fiber`; a second PDO gets a non-persistent connection. Use them in
  isolated/classic mode; use `Cairo\Pool` in fiber mode.
- **Redis**: Predis and phpredis go over hooked streams. phpredis needs the
  native image or glibc binary (not in the static binary), and is listed
  with a gate for each connection once loaded: a shared `Redis` object
  gives each fiber its own reply; `MULTI`/`EXEC`, pipelines and
  subscriptions still need a client of their own. Predis: one client per
  fiber (a pool).

## Finding what still blocks

```php
Config::detectBlocking(0.1); // log what holds its thread > 100 ms, with its stack: a C call, not a PHP loop (time slices)
Config::heavyRoutes(0.05);   // warn per route that runs PHP > 50 ms without yielding
Config::slowRequests(1.0);   // log requests > 1 s with where the time went
```

```
cairo: blocking: request 5 kept its PHP thread busy for 109ms; other requests on the thread waited. At:
  /app/routes/report.php:30 in {closure}()
level=WARN msg="a blocking call held the PHP thread" function=socket_read extension=sockets call=recv ms=302
```

CPU → `offload()`. An unhooked extension call → `nonBlocking(['that_ext'])`.
Isolated mode does not report blocking. Keep the detectors off in
production unless investigating.

## Limits

- A long single C call cannot be interrupted until it returns.
- A fiber the app makes itself (`new Fiber`) is not scheduled by Cairo: PHP
  waits inside it block the thread (and still end at the deadline).
- A deadline keeps running while a fiber waits for its turn at a gate.
- A transaction that waits on something else while another request on the
  thread waits for its lock inside a turn-taking extension can stall until
  a lock timeout: fetch first, then begin; or use `concurrent: true` with a
  connection per request; or a short lock timeout.

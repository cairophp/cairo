# Connection pools

Each fiber needs its own connection. `Cairo\Pool` keeps a pool per PHP thread
(build it in `server.php`, which every thread runs):

```php
$db = new Cairo\Pool(fn () => new PDO($dsn, $user, $pass), max: 10);

$pdo = $db->get();                                  // this fiber's, returned when it ends
$db->with(fn (PDO $pdo) => $pdo->query('SELECT 1')); // borrowed for the callback only
```

When all connections are in use, `get()` suspends the fiber until one comes
back. Using one connection from two fibers at once throws instead of
corrupting the protocol. A connection is dropped instead of given back when
the request was cancelled or past its deadline while holding it (a wait it was
in may have cut a reply short), and, with `with()`, when the callback throws.
After a connection error with `get()`, call `discard()`.

The pool keeps its count however the code that has a connection ends: a
request that is [stopped at its deadline](context.md) in the middle of a
`with()` callback, or while the factory connects, frees its place.

`get()` under a shorter budget (`$ctx->withTimeout(2)->run(...)`) returns the
fiber's connection all the same, and the fiber keeps it after `run()`
returns. When that budget ran out, the connection may have been cut off in
the middle of an answer: the fiber's next `get()` returns another, and the
first is dropped.

```php
try {
    $rows = $ctx->withTimeout(2)->run(fn () => $db->get()->query($report)->fetchAll());
} catch (Cairo\Context\DeadlineExceeded) {
    $rows = $db->get()->query($summary)->fetchAll();   // a new connection
}
```

## Waiting for a connection

```php
$db = new Cairo\Pool($factory, max: 10, acquireTimeout: 2.0);
```

- Without `acquireTimeout`, a request waits until a connection comes back,
  or until the request ends: at its deadline (`Middleware::timeout()`), or
  when its client went away. Its `get()` throws a
  `Cairo\Context\ContextException` then.
- With `acquireTimeout`, `get()` also throws a `Cairo\PoolTimeout` after
  that many seconds.

A request that keeps its connection while it waits for tasks that take
connections of the same pool (`async()`, each with its own `get()`) needs a
pool with room for both: when every connection is held by a request that
waits for its tasks, none comes back for them, and they wait until the
deadline. Give such a pool more connections than the thread has requests in
flight, or give the request's connection back before the tasks start
(`put()`, or `with()` instead of `get()`).

Turn a `PoolTimeout` into a 503: it means the pool is too small for the
load, or a query is slow. `stats()` returns `open`, `idle`, `waiting` and
`max`.

## What the next request gets

A connection is reset before another fiber uses it:

- A PDO transaction a request left open is rolled back.
- `reset:` adds your own step after that, for example
  `reset: fn (PDO $pdo) => $pdo->exec('DISCARD ALL')` on PostgreSQL when
  requests change session settings. It runs on every return, so keep it
  cheap.
- A connection whose reset throws, or leaves a transaction open, is
  dropped, and the pool opens a new one.

Everything else a request did to its connection reaches the next request
that has it, as with any pool: session variables and settings (`SET @var`,
`SET time_zone`, `SET search_path`, `USE`), the transaction isolation set
for the session, temporary tables, the locks a session holds
(`GET_LOCK()`, `pg_advisory_lock()`) and prepared statements. Set what a
request needs in every request that needs it, release what it takes, or
have `reset:` clear the session (PostgreSQL's `DISCARD ALL`). MySQL and
MariaDB have no SQL statement that clears a session, and PDO no way to ask
for it: where requests must not see each other's session there, give each
request a connection of its own instead of a pool.

## Retiring connections

```php
$db = new Cairo\Pool($factory, max: 10, maxLifetime: 1800, maxIdleTime: 300);
```

`maxLifetime` and `maxIdleTime` are in seconds (0: no limit). Set them below
the server's own idle timeout (`wait_timeout` on MySQL) and any firewall's,
so a request never gets a connection the other side has already closed.
A connection's age is counted by the time of day and by the clock that
nobody sets, and the older of the two counts: a system clock that is set
back keeps no connection past its limit, and the time a machine was
suspended counts too.

`examples/pool` has a runnable server with each of these (`stopped.php` for
requests that are stopped at their deadline).

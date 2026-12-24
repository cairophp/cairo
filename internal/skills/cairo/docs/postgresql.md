# PostgreSQL

`pgsql:` DSNs go to PHP's own `pdo_pgsql`, on libpq, in every Cairo binary
and image. Everything it does works as under PHP-FPM, with PHP's own
behaviour and error messages: prepared statements, transactions,
`lastInsertId()`, `getColumnMeta()`, the `PDO::PGSQL_ATTR_*` attributes,
LISTEN/NOTIFY, COPY and large objects. On PHP 8.4 and newer the same
methods are on `Pdo\Pgsql` as well.

```php
$pdo = new PDO('pgsql:host=127.0.0.1;port=5432;dbname=app', 'app', 'secret');
$st = $pdo->prepare('SELECT * FROM users WHERE id = :id');
$st->execute(['id' => 7]);
```

## Waits suspend only the fiber

libpq waits for the server whenever a query, a connect, a COPY or a large
object needs its answer. Inside a request fiber Cairo parks that fiber on
the thread's own event loop (`Hook::PGSQL`) and the thread runs its other
fibers meanwhile. With one PHP thread, 50 requests running `pg_sleep(1)`
finish in about 1 second.

```php
$pdo->exec('LISTEN jobs');
// Waits up to 5 s; in a request fiber only this fiber waits.
$note = $pdo->pgsqlGetNotify(PDO::FETCH_ASSOC, 5000);
```

`pgsqlGetNotify()` with a timeout waits the same way.

## One round trip a statement

A new connection has `PDO::PGSQL_ATTR_DISABLE_PREPARES` on, unless its
options set it: `prepare()` and `execute()` then send the statement and its
parameters in one round trip, instead of three (prepare, execute,
deallocate). Placeholders still go as parameters, never in the SQL text. To
keep statements prepared on the server, ask for it:

```php
$pdo = new PDO($dsn, $user, $pass, [PDO::PGSQL_ATTR_DISABLE_PREPARES => false]);
```

On a real request that makes two queries this default measured 33% more
requests per second in fiber mode and 47% in isolated mode than Cairo 0.7's
driver.

## Statements the server keeps prepared

One round trip is as few as a statement can have, but the server still
parses and plans the same SQL again for every request. A connection that
asks for it has the server keep the statements it runs again and again
(from the release after 0.19):

```php
$pdo = new PDO($dsn, $user, $pass, ['cairo.keep_statements' => true]);
```

Nothing else changes in the code. From a statement's fifth use on that
connection, Cairo has the server prepare it once and runs it by name from
then on, still in one round trip and with the same parameters. It is what
the PostgreSQL drivers of other languages do by themselves. The gain is the
parse and plan the server no longer does, so it shows on connections that
live across requests (a [`Cairo\Pool`](pools.md), a framework's connection
on a thread, a persistent connection) and grows with the statement: on one
CPU beside its database, a page of two lookups by key went from about 5,000
to 7,700 requests a second, and a page of one join from 4,300 to 7,900.

The option is a string key, which PDO itself passes over, so the same
options connect under any PHP. It is off unless you set it, for one reason:

- **A pooler between the app and the server must know prepared
  statements.** PgBouncer does in session mode, and in transaction mode
  from 1.21 with `max_prepared_statements` above 0 (its default from
  1.24). Behind a pooler that does not, the server answers that it has no
  such statement; Cairo then runs the statement as it came, and after the
  third time the connection keeps none any more. Nothing fails, but
  nothing is gained either, so leave the option out there.

What it does and does not do:

- A statement is run by its kept name only **outside a transaction**.
  There, a statement that the server no longer has (`DEALLOCATE ALL`,
  `DISCARD ALL`) or whose result has other columns now (a migration that
  ran meanwhile) is run again as it came, and your code sees nothing of
  it. Inside a transaction every statement goes as it came.
- A connection keeps **256 statements** and 1 MiB of their text; the one
  used longest ago makes room. A statement of more than 16 KiB is never
  kept. SQL with its values
  written into the text is a new statement each time and is never kept:
  use placeholders.
- The server may run a kept statement with a plan made for any value of
  its parameters, where it planned for the values each time before. For a
  table whose values are very unevenly spread that plan can be the slower
  one: PostgreSQL's `plan_cache_mode` decides, and leaving the option off
  for that connection is the other way.
- Each connection's names are its own (`cairo_` and random digits), and
  show in `pg_prepared_statements`.

In Laravel the option goes into the connection's `options` in
`config/database.php`, in Symfony into `driverOptions` of the Doctrine
connection.

## Deadlines and clients that leave

When the request's deadline passes, or its client goes away, in the middle
of a query, the query's wait ends at once with the context's exception
(`Cairo\Context\DeadlineExceeded` or `Cairo\Context\Canceled`), and
`Context::withTimeout()` works the same for one query. The server still
runs the query and sends its answer, so Cairo closes that connection: its
next statement fails rather than read the answer of the one that was cut.
Open a new `PDO` for what follows; a `Cairo\Pool` drops a connection whose
callback threw.

A transaction that a request left open is rolled back when the request
ends, and `rollBack()` still reaches the server after the deadline or when
the client has left: see
[A PDO transaction ends with its request](runtime-hooks.md#a-pdo-transaction-ends-with-its-request).

Use one `PDO` per fiber (for example through [`Cairo\Pool`](pools.md)): a
connection runs one query at a time.

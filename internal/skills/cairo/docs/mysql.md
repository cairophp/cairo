# MySQL and MariaDB

Cairo uses PHP's own drivers for MySQL: PDO MySQL and mysqli, both on
mysqlnd. Existing code needs no changes. Inside a request fiber a query
suspends only its fiber (`Hook::SOCKETS`, see [Runtime hooks](runtime-hooks.md)):
the PHP thread watches the connection's socket and runs other requests until
the reply arrives, and the request's deadline ends the wait.

```php
$db = new Cairo\Pool(fn () => new PDO('mysql:host=127.0.0.1;dbname=app', $user, $pass), max: 10);

$http->get('/users/{id}', function (Request $req) use ($db): Response {
    $user = $db->with(function (PDO $pdo) use ($req): array|false {
        $st = $pdo->prepare('SELECT id, name FROM users WHERE id = ?');
        $st->execute([$req->param('id')]);
        return $st->fetch(PDO::FETCH_ASSOC);
    });
    return Response::json($user);
});
```

A connection runs one query at a time, so each fiber needs its own: keep them
in a [connection pool](pools.md).

A transaction that a request left open is rolled back when the request ends,
and `rollBack()` still reaches the server after a deadline: see
[A PDO transaction ends with its request](runtime-hooks.md#a-pdo-transaction-ends-with-its-request).

## One round trip a statement in Laravel

PDO MySQL can run a statement with parameters in two ways:

- **Emulated prepares**: PHP escapes the values, puts them into the SQL and
  sends it once. This is PDO's own default for MySQL.
- **Server-side prepares**: the statement is prepared on the server in one
  round trip and executed in a second one.

Laravel turns the first off, so each query of a Laravel app is two round
trips. Two lines in `config/database.php` make it one, for the `mysql` and
the `mariadb` connection:

```php
'options' => extension_loaded('pdo_mysql') ? array_filter([
    // ... the options that are there already
]) + [
    PDO::ATTR_EMULATE_PREPARES => true,      // one round trip a query
    Mysql::ATTR_MULTI_STATEMENTS => false,   // one statement a call: keep it with the line above
] : [],
```

Add them behind `array_filter()`, as here, and not inside it: in many
versions of that file it drops every value that is `false`, and the second
line would be gone without a word. `Mysql` is `Pdo\Mysql`, which the file of
a current Laravel app imports; in one that does not, write
`PDO::MYSQL_ATTR_MULTI_STATEMENTS`. Then run `cairo run artisan config:cache`
again if you cache the configuration, and reload or restart the server.

**What it gives.** Measured on Cairo 0.19.0 with PHP 8.6 and Laravel 13 in
fiber mode, MariaDB on the same machine, both settings served at the same
time on one CPU:

| Request | CPU time per request | Requests per second |
|---|---|---|
| One row and its author (2 queries), as JSON | -10% | +12% |
| A page of 20 rows (3 queries), as JSON | -9% | +13% |

A database on another machine is further away, so there each query also gets
its answer sooner by one trip over the network.

**Why the second line belongs to the first.** A statement that the server
prepares can only be one statement. An emulated one is sent as text, and
mysqlnd lets a text hold several, separated by `;`. Values that you bind
(`where('id', $id)`, `whereRaw('id = ?', [$id])`) are escaped and safe either
way. SQL that is put together from strings with user input in it is an SQL
injection either way, but with the first line alone it could also carry a
second statement, such as a `DELETE`. With the second line the server refuses
that with a syntax error, as it does with Laravel's own setting.

**What stops working.** `DB::unprepared()` with several statements in one
call, which some migrations use to load a `.sql` file, fails with a syntax
error; with one statement it works as before. Call it once for each
statement, or give those migrations a connection of their own without the two
lines. `php artisan migrate` loads the file of `schema:dump` with the `mysql`
client, so that is not affected.

**What stays the same.** The PHP types of the results: integers and floats
still come back as `int` and `float`, and decimals as strings.

An app that makes its own `new PDO('mysql:...')` has emulated prepares
already, and needs only the second option:

```php
$pdo = new PDO($dsn, $user, $pass, [Pdo\Mysql::ATTR_MULTI_STATEMENTS => false]);
```

[PostgreSQL](postgresql.md#one-round-trip-a-statement) needs none of this:
Cairo sends a statement and its parameters in one round trip there by
default.

## mysqlnd's statistics are off

A server and a script of `cairo run` start with `mysqlnd.collect_statistics`
off, so an app has nothing to set. PHP's own command line (`cairo run -r`,
the name `php`) keeps PHP's default, which is on.

**What that turns off.** While it works, mysqlnd counts what it does in about 160
counters: bytes sent, packets received, rows fetched and so on. Only
`mysqli_get_client_stats()`, `mysqli_get_connection_stats()` and the mysqlnd
section of `phpinfo()` read them.

**Why it costs more on Cairo than on PHP-FPM.** The counters are one table
for the whole process. Cairo runs PHP's thread-safe build, where every
increment of a counter takes a lock on that table. With several PHP threads
running queries at the same time, the threads queue on the lock, and a thread
that has to wait for it sleeps in the kernel. The more rows a query returns,
the more often it takes the lock. PHP-FPM does not pay this: each of its
processes has its own counters and needs no lock.

**What it gives.** Measured on 2 CPUs with 4 PHP threads and 64 connections:

| Request | Statistics on | Statistics off | Change |
|---|---|---|---|
| Two queries (one row, then 20 rows) and a 1.5 KB JSON answer | 12,084 req/s | 15,360 req/s | +27% |
| One query that returns one row | 29,554 req/s | 32,052 req/s | +8.7% |

Each row is its own run, with on and off taking turns, so compare within a
row. With the statistics on, the first request made about 20 system calls to
sleep on the lock and be woken; with them off, fewer than one.

**What you lose.** The three readers above report zeros. Queries, results,
errors, transactions and the MySQL server's own statistics (`SHOW STATUS`,
the slow query log, `performance_schema`) are not affected. If a monitoring
tool of yours reads the client statistics, turn them on again in the php.ini
that Cairo loads (`cairo run --php-ini FILE`, see [Building](building.md)
for how Cairo finds its php.ini):

```ini
mysqlnd.collect_statistics = 1
```

`mysqlnd.collect_memory_statistics` is a separate setting and is already off
by default.

# Which level each extension can take

An extension that waits on sockets of its own holds its PHP thread unless
it is on [the list](nonblocking.md). Cairo lists the ones on this page by
itself once they are loaded, and `nonBlocking()` lists any other, or gives
one another level. An entry has one of three levels: it takes turns, it has
a gate for each connection (`perConnection: true`), or it is
`concurrent: true`. This page goes through PHP's extensions and says for
each one which level it has with no line of yours, and which levels it can
take.

The short version:

- **With no line of yours, an extension has the fastest level that was
  measured right**, on connections of their own and on one that fibers
  share. There is nothing to choose.
- **Taking turns is the safe answer** for every extension that an entry
  helps at all. When in doubt about one of your own, leave it there.
- **`perConnection: true` and `concurrent: true` are a yes only where a
  table says so and says "measured".** For anything else,
  [test it](extension-levels.md#testing-an-extension-yourself) before you
  rely on it.
- At the concurrent level **each fiber needs a connection of its own**,
  whatever the extension.

## How the answers were found

**Measured** means it ran on Cairo 0.9 for this page, on one PHP thread, in
Cairo's [native image](docker.md) with PHP 8.5.13. Five fibers, each with a
connection of its own, each ask a question that the server answers after
0.3 s. An extension passes a level when every fiber gets its own answer and
the thread never stands still. At the concurrent level the five must also
finish in about the time of one, and so must 40 at once, five times in a
row. The same five fibers then share one connection, to see how that fails.

The servers were MariaDB 11.8, PostgreSQL 16, Firebird 5, SQL Server 2022,
Oracle Database Free 23, OpenLDAP, Samba, Dovecot, RabbitMQ 3,
MongoDB 7, Redis 7 and memcached 1.6. The extensions from PECL were
memcached 3.4.0, redis 6.3.0, mongodb 2.5.9, amqp 2.2.0, ssh2 1.6.1,
gearman 2.2.1, rdkafka 6.0.5, imap 1.0.3, smbclient 1.2.0, grpc 1.85.4,
oauth 2.0.10, solr 2.9.3, pecl_http 4.3.1, gnupg 1.5.4, sqlsrv and
pdo_sqlsrv 5.13.3 (Microsoft's ODBC driver 18.7), oci8 3.4.1 and
pdo_oci 1.2.0 (Instant Client 21). odbc ran with MariaDB's driver 3.1 and
with Microsoft's.

The level of a gate for each connection, and the list of loaded
extensions, were measured the same way on Cairo 0.12 with a build of that
change, with the same servers and extensions.

A row that says **not run** names an extension that was left out, and
[why](extension-levels.md#extensions-that-were-not-run).

## Extensions that need no entry

Cairo has [hooks](runtime-hooks.md) of its own for these. Fibers are inside
them at the same time from the start.

| Extension | Waits through | Fibers at once | Found by |
|---|---|---|---|
| PHP's streams: `file_get_contents()` and `fopen()` over HTTP, `fsockopen()`, `stream_socket_client()` | the streams hook | yes, each fiber on a socket of its own | measured |
| dom, simplexml loading a URL (`DOMDocument::load()`, `simplexml_load_file()`) | PHP's streams | yes | measured |
| soap | PHP's streams | yes | measured |
| curl | the curl hook | yes, each fiber on a handle of its own | measured |
| oauth, solr | libcurl, through the curl hook | yes, each fiber on an object of its own | measured |
| mysqli, PDO MySQL | mysqlnd, on PHP's streams | yes, each fiber on a connection of its own | measured |
| pgsql, PDO PostgreSQL | the libpq hook | yes, each fiber on a connection of its own | measured |
| redis (phpredis) | PHP's streams, and a [gate for each connection](#phpredis-on-a-client-that-tasks-share) once it is loaded | yes, each fiber on a connection of its own; fibers that share a client take turns on it | measured |
| `shell_exec()`, `exec()`, `system()`, `proc_open()` with its pipes and sockets, `stream_socket_pair()` | Cairo's own list | yes | measured |
| `gethostbyname()`, `gethostbynamel()` | the DNS hook | yes | measured |
| `dns_get_record()`, `checkdnsrr()`, `getmxrr()`, `gethostbyaddr()` | Cairo's own list | yes | measured |
| `mail()`, `mb_send_mail()`, `popen()` with `pclose()` | Cairo's own list | yes | measured |
| sysvsem (`sem_acquire()`), sysvmsg (`msg_receive()`, `msg_send()`) | Cairo's own list | yes, in turn for a semaphore | measured |

Forty fibers at once took about the time of one in every row but the
semaphore's, which is one fiber at a time by its nature. Up to Cairo 0.9.0
the lookups of DNS records, `mail()`, a semaphore and a message queue held
the thread, and a fiber that waited for a semaphore another fiber of its
thread held never got it. Forty lookups against a resolver that took 0.3 s
now take 0.6 s where they took 12 s.

Starting 40
child processes at once held the thread for 60 to 90 ms: starting a process
is work of the thread, and only waiting for it is not.

A connection that two fibers use at once fails here as it does anywhere.
With five fibers on one connection:

- mysqli threw `Commands out of sync` for four of them, and PDO MySQL threw
  error 2014 for two.
- With pgsql and PDO PostgreSQL the request hung until its deadline.
- With redis, up to Cairo 0.16.0, the fibers read each other's replies.
  The request ended only with the extension's read timeout of 60 s, in
  errors such as `protocol error, got 'v' as reply type byte`. The thread
  stayed free meanwhile. A loaded phpredis now has a gate for each
  connection with no line of yours, and each fiber gets its own reply:
  [phpredis on a client that tasks share](#phpredis-on-a-client-that-tasks-share).
- A curl handle that a second fiber used failed with `easy handle already
  used in multi handle`, and a socket of `fsockopen()` with `socket is
  already in use by another fiber`.
- With one `OAuth` object four of five fibers got answers that were mixed
  from several replies, and no error. Give each fiber its own.

An app that shares one connection between requests can list the driver. A
client that a framework keeps for the life of the worker, a singleton or a
static property is such a connection. Listed, the driver takes turns, and
the same five fibers on one connection each got their own answer:

```php
Config::nonBlocking(['pdo:mysql']);   // or 'mysqli', 'pdo:pgsql', 'pgsql'
```

Requests that share a connection share its transaction too. Taking turns
orders their calls and nothing more.

### phpredis on a client that tasks share

phpredis keeps its connection in a PHP stream, so its waits suspend the
fiber with nothing listed. That is also how a shared client went wrong: one
task sent its command and waited for the reply, another task of the same
thread sent its own on the same connection, and each read what was meant
for the other. A framework hands every caller the same client, so six
`async()` tasks in one request are enough.

So a loaded phpredis is on [Cairo's list](nonblocking.md#extensions-that-are-listed-once-they-are-loaded)
with a gate for each connection: a call on a client waits while another
fiber is inside a call on the same client, and clients of their own are
used at the same time. There is nothing to write in `server.php`.

The gate is for one call. What spans several calls on one client is not
one call: between `multi()` and `exec()`, inside a `pipeline()`, after
`select()` or `auth()`, another fiber's command can come on the same
client between two of yours, also when nothing of yours waits (a [time
slice](time-slices.md) can end there). Give such work a client of its own
(a [pool](pools.md)'s, or one made for the request), or keep the turn
around it with `Cairo\keepTurn()`.

Measured with phpredis 6.2.0, Redis 7 and PHP 8.4. Forty requests at once,
each with six tasks on one client that read a key of their own, 240 values
in all:

| phpredis | Values that were the task's own, fiber mode | Isolated mode |
|---|---|---|
| Not listed (Cairo up to 0.16.0) | 6 to 35 of 240, and requests that hung for 30 s | 39 to 49 of 240 |
| A gate for each connection (now, with no line) | 240 of 240 | 240 of 240 |
| Taking turns (`nonBlocking(['redis'])`) | 240 of 240 | 240 of 240 |
| `concurrent: true` | 33 to 40 of 240 | 25 to 30 of 240 |

The gate costs a call nothing that could be measured. Requests a second on
2 PHP threads, 32 clients, 50 commands a request:

| phpredis | A client for each request | One client that six tasks share |
|---|---|---|
| Not listed | 1,074 and 1,141 | 206 to 240, with wrong values |
| A gate for each connection | 1,077 and 1,113 | 422 and 455 |
| Taking turns | 355 and 383 | 415 and 426 |

Taking turns is slower with a client for each request because every call of
the thread waits for every other, whichever client it is on. Leave phpredis
at its gate.

A gate orders calls and nothing more. `MULTI` to `EXEC`, a pipeline and a
subscription are several calls that belong together: on a client that
fibers share, another fiber's command lands in the middle. Give such code a
client of its own. Predis is PHP code on a stream and has no gate: two
fibers on one Predis client fail with `socket is already in use by another
fiber`, so each fiber takes its own, from a [pool](pools.md) for instance
(the Laravel runtime pools Predis by itself).

## Extensions with waits of their own

"With no line" is the level Cairo gives the extension once it is loaded.
The three columns after it say which levels it can take in an entry of
yours. At the concurrent level the yes always means: with each fiber on a
connection (a socket, a handle, an object) of its own.

| Extension | Entry | With no line | Taking turns | `perConnection: true` | `concurrent: true` | Found by |
|---|---|---|---|---|---|---|
| sockets | `'sockets'` | a gate for each connection | yes | **yes** | **yes** | measured, and in Cairo's own tests |
| ftp | `'ftp'` | a gate for each connection | yes | **yes** | **yes** | measured |
| ldap | `'ldap'` | a gate for each connection | yes | **yes** | **yes** | measured |
| sqlite3, PDO SQLite | `'sqlite3'`, `'pdo:sqlite'` | its waits for a lock, with a gate for each connection (from 0.21) | yes | PDO SQLite: yes, no faster. sqlite3: not measured since a result shares its connection's gate | **yes** | measured |
| dba | `'dba'` | not listed | yes | yes, no faster | **yes** | measured |
| snmp | `'snmp'` | takes turns | yes | **no** | **no** | measured |
| odbc | `'odbc'` | a gate for each connection | yes | **yes** | **yes** | measured |
| sqlsrv | `'sqlsrv'` | a gate for each connection | yes | **yes** | **yes** | measured |
| PDO dblib | `'pdo:dblib'` | a gate for each connection | yes | **yes** | **yes** | measured |
| PDO ODBC, PDO sqlsrv, PDO Firebird | `'pdo:odbc'`, `'pdo:sqlsrv'`, `'pdo:firebird'` | a gate for each connection | yes | **yes** | **yes** | measured |
| PDO OCI | `'pdo:oci'` | takes turns | yes | **no** | yes, [16 fibers at once](nonblocking.md#concurrent-with-a-limit) on a thread | measured |
| oci8 | `'oci8'` | takes turns | yes, but for the goodbye | **no** | **no** | measured |
| memcached | `'memcached'` | a gate for each connection | yes | **yes** | **yes**, a `Memcached` object for each fiber | measured |
| gearman | `'gearman'` | a gate for each connection | yes | **yes** | **yes** | measured |
| amqp | `'amqp'` | a gate for each connection | yes | **yes** | **yes** | measured |
| mongodb | `'mongodb'` | a gate for each connection | yes | **yes**: managers of one URI take turns with each other | not with the driver's shared client, which is its default | measured |
| ssh2 | `'ssh2'` | a gate for each connection | in part: reading a command's output holds the thread | in part, as taking turns | **yes** | measured |
| imap | `'imap'` | takes turns | yes | passed, but read the note | passed with a connection for each fiber, but read the note | measured |
| pecl_http | `'http'` | a gate for each connection | **do not load it**: read the note | **do not load it** | **do not load it** | measured |
| grpc (PECL) | `'grpc'` | takes turns | yes | **no** | **no** | measured |
| smbclient | `'smbclient'` | takes turns | yes | **no** | **no** | measured |
| gnupg | `'gnupg'` | takes turns | yes | **no** | **no** | measured |

### A gate for each connection, measured

One PHP thread, and every question is answered after 0.3 s. Times in ms for
five fibers with a connection each / five fibers on one connection that
they share / forty fibers at once with a connection each. "Over 60 s" is a
run that was given up.

| Extension | Not listed | Taking turns | A gate for each connection |
|---|---|---|---|
| sockets | 1,517 / 1,807 / 12,252 | 1,528 / 1,809 / 12,233 | 306 / 1,807 / 387 |
| ftp | 7,569 / 2,117 / over 60 s | 7,567 / 2,117 / over 60 s | 1,524 / 2,116 / 1,560 |
| ldap | 3,035 / 1,813 / 24,355 | 3,031 / 1,814 / 24,352 | 617 / 1,813 / 666 |
| gearman | 3,053 / 1,821 / 24,400 | 3,047 / 1,817 / 24,375 | 614 / 1,819 / 662 |
| pecl_http | 1,541 / 1,860 / 13,532 | 1,542 / 1,814 / 12,292 | 552 / 1,818 / 371 |
| PDO dblib | 9,153 / 3,628 / over 60 s | 9,139 / 3,637 / over 60 s | 1,854 / 3,630 / 1,945 |
| PDO ODBC (MariaDB) | 13,574 / 3,617 / over 60 s | 13,564 / 3,622 / over 60 s | 2,711 / 3,616 / 2,816 |
| PDO ODBC (SQL Server) | 9,191 / 3,635 / over 60 s | 9,197 / 3,636 / over 60 s | 1,835 / 3,632 / 1,965 |
| PDO sqlsrv | 3,029 / 3,635 / 24,201 | 3,032 / 3,633 / 24,266 | 1,843 / 3,632 / 1,938 |
| PDO Firebird | 15,453 / 5,421 / over 60 s | 15,173 / 5,418 / over 60 s | 3,061 / 5,418 / 3,288 |
| memcached | 1,530 / 1,814 / 12,250 | 1,530 / 1,812 / 12,238 | 315 / 1,814 / 385 |
| mongodb (`disableClientPersistence`) | 4,551 / 2,124 / 37,443 | 4,551 / 2,119 / 36,485 | 921 / 2,124 / 1,025 |
| sqlsrv | 1,508 / 1,807 / 12,080 | 1,515 / 1,815 / 12,149 | 1,556 / 1,817 / 1,688 |
| odbc (MariaDB) | 10,577 / 1,817 / over 60 s | 10,645 / 1,810 / over 60 s | 2,126 / 1,815 / 2,206 |
| odbc (SQL Server) | 10,706 / 3,638 / over 60 s | 10,726 / 3,634 / over 60 s | 2,163 / 3,637 / 2,311 |
| amqp | 12,122 / 7,249 / over 60 s | 12,099 / 7,249 / over 60 s | 2,437 / 7,264 / 2,526 |
| ssh2 | 2,349 / 2,053 / 22,639 | 2,289 / 2,050 / 20,296 | 1,252 / 2,063 / 3,728 |

Every answer in the table was right. Not listed, the thread stood still for
the whole of each time. Listed at either level it served other requests
meanwhile. With a connection for each fiber, a gate for each connection was
as fast as the concurrent level, and on a shared connection it was right
where the concurrent level failed.

sqlsrv gains only with more than five fibers. ssh2 stays behind the
concurrent level (0.5 s for five), because reading a command's output
holds the thread at this level as it does taking turns.

### Several things on one connection

In six of these extensions several things are one connection: a statement
beside its connection (odbc, sqlsrv), a channel and its queue (amqp), an
sftp resource beside its session (ssh2), the `Memcached` objects of one
persistent id, the `Manager` objects of one URI (mongodb). Cairo
[ties each to its connection](nonblocking.md#a-gate-for-each-connection),
and a call on any of them waits at that connection's gate.

Measured with five fibers on one connection, three runs each on a fresh
server: five `Memcached` objects with one persistent id, five `Manager`
objects with one URI, a channel for each fiber on one `AMQPConnection`, a
queue for each fiber on one channel, prepare, execute and fetch on one odbc
connection and on one sqlsrv connection, a session with its sftp resource.
Every fiber got its own answer in every run, in the time that taking turns
takes, and the thread served other requests meanwhile. With the tie
switched off the same cases hung or answered wrong.

The tie costs nothing where connections are separate. Five different
persistent ids, and five different URIs, ran at the same time. A cursor
over six batches on a shared `Manager` came back whole for each of five
fibers. 50,000 statements, channels and cursors made and freed in one
request left memory flat.

Two `Manager` objects with the same URI and different options take turns
with each other: the URI is all that Cairo compares.

The other extensions take turns with no line, because a gate for each
connection was not right for them:

- **snmp, oci8, grpc, smbclient, gnupg.** They keep something for the
  whole thread, or a lock across the wait, so they fail as at the
  concurrent level.
- **PDO OCI.** Forty fibers that connected at once ended the server
  process, as too many statements at once
  [do](nonblocking.md#concurrent-with-a-limit).
- **imap.** It passed, and takes turns all the same: read its note below.

What stands behind each row:

- **ftp.** Five fibers took 1,510 ms with no entry (the thread stood still
  for all of it), 1,515 ms taking turns with the thread free, and 303 ms
  concurrent. Forty at once took 306 ms. On one shared connection the
  concurrent level failed with `socket is already in use by another fiber`,
  and the connection was of no use afterwards.
- **ldap.** One search through a slow link took 0.6 s. Five took 3.6 s with
  no entry and taking turns, and 0.9 s concurrent, as did forty. A handle
  that two fibers use at the concurrent level **freezes the thread**: the
  LDAP library locks the handle across its wait, and the second fiber waits
  for that lock on the thread itself. Taking turns, a shared handle works.
- **sqlite3 and PDO SQLite.** The one wait in SQLite is for a database that
  another connection has locked, up to the busy timeout (a minute with PDO's
  default). From 0.21 it suspends only its fiber, with no line of yours: 50
  requests on one thread that waited for a lock held for 1 s were done after
  1.1 s, and a request's deadline ends the wait. Up to 0.20.0 that wait held
  the thread, and a request of the same thread that had the lock could not
  give it back: both stood still until the busy timeout. Reading, writing and
  syncing the file is disk work and stays on the thread. A line of yours
  changes that for the syncs, and each commit then costs more: 1.0 to 1.3 ms,
  against 0.7 ms. Taking turns orders the writers: five that queue at the gate
  were done in 443 ms, against 839 ms for five that ask SQLite again and
  again. But a request that keeps a transaction open across another wait then
  waits at the gate for the one that waits for its lock ([a lock that outlives
  a call](nonblocking.md#a-lock-that-outlives-a-call)). At the concurrent
  level a connection that fibers share fails with errors such as
  `no such table`. **Connections that share a cache** (`cache=shared` in the
  name, or an `ATTACH` with it) are the exception: once the process has opened
  one, SQLite's waits hold the thread, at every level. Such connections have a
  lock inside SQLite in common, which a second fiber would wait for on the
  thread, for good; up to 0.20.0 a line of yours for SQLite could freeze the
  thread that way.
- **snmp.** The net-snmp library waits on the sockets of all its open
  sessions together. With five `SNMP` objects at the concurrent level, one
  request failed with `socket is already in use by another fiber` and the
  thread stood still for 0.9 s. Taking turns, every answer was right and
  the thread was free.
- **memcached.** Five fibers took 1,525 ms with no entry (the thread stood
  still for all of it), 1,518 ms taking turns with the thread free, and
  317 ms concurrent. Forty at once took 323 to 356 ms. On one shared object
  the concurrent level failed with `socket is already in use by another
  fiber`, and the object worked again afterwards. A `Memcached` object with
  a persistent id is one connection for the whole thread, so it counts as
  shared.
- **gearman.** One job through the slow link took 0.6 s. Five took 3,046 ms
  with no entry and taking turns, and 613 ms concurrent. Forty at once took
  655 to 677 ms. A client that fibers share at the concurrent level failed
  after 40 s and was of no use afterwards.
- **amqp.** Connecting, opening a channel and getting a message all wait on
  the fiber: five fibers took 12.1 s with no entry and taking turns, and
  2.4 s concurrent, the time of one. So does the goodbye: when PHP frees an
  `AMQPConnection`, the library closes it with one more round trip, and the
  thread stood still for 0 to 4 ms of its 0.3 s. A
  connection that fibers share at the concurrent level never answered at
  all: a shared amqp connection takes turns, never `concurrent: true`.
- **mongodb.** Queries wait on the fiber at both levels. By default the
  driver keeps one client for every `Manager` with the same URI, so
  requests share its connection: take turns, where five fibers on one
  `Manager` each got their own answer. At the concurrent level the same
  five failed with `No suitable servers found`. With the driver option
  `disableClientPersistence` each `Manager` has a connection of its own:
  five fibers then took 0.9 s at the concurrent level, the time of one,
  and freeing a `Manager`, which is one more round trip, waits on the fiber
  as with amqp.
- **ssh2.** Connecting, logging in and starting a command wait on the fiber
  once the extension is listed. The command's output is another matter: the
  channel is a PHP stream, read with `stream_get_contents()` or `fread()`,
  and those are not functions of the extension. At the concurrent level
  that read waits on the fiber too: five fibers, each with a connection of
  its own, took 0.5 s, the time of one, and the thread stood still for
  5 ms. Forty at once took 1.1 to 1.2 s, with every answer right. Taking
  turns, the read holds the thread for the 0.3 s the command takes
  ([a stream that an extension hands to PHP](extension-levels.md#what-no-entry-covers)).
- **dba.** The wait is for the lock of the database file. With no entry
  it held the thread for the 0.3 s another process kept the lock, and
  listed it waited on the fiber at both levels.
- **odbc, sqlsrv and PDO dblib.** odbc ran against MariaDB and against
  SQL Server, sqlsrv and PDO dblib against SQL Server. With no entry every
  round trip held the thread. Listed, five fibers with a connection each
  took the time of one at the concurrent level, and so did forty. A
  connection to SQL Server that fibers share at the concurrent level
  **freezes the thread**, with odbc, sqlsrv and PDO sqlsrv alike:
  Microsoft's driver keeps a lock of its own across its wait, as the LDAP
  library does. Taking turns, a shared connection works.
- **PDO ODBC, PDO sqlsrv, PDO Firebird and PDO OCI.** The queries wait on
  the fiber at both levels, and so does the goodbye: these drivers tell
  the server when a statement or a connection is given up, one round trip
  when PHP frees the `PDOStatement` (SQL Server) or the `PDO` object
  (MariaDB through ODBC, Oracle, and Firebird with two round trips). Five
  fibers with a connection each took the time of one at the concurrent
  level for every one of them. Up to Cairo 0.9.0 that goodbye held the
  thread under an entry that names the driver.
- **PDO OCI, many statements at once.** Fibers put many statements on one
  thread at the same time, and Oracle's client took 21 of them: every
  answer was right. With 22 or more at once on a thread the client ended
  the whole server process, every time. Taking turns, forty
  fibers passed, one statement at a time. So `'pdo:oci'` has a
  [limit](nonblocking.md#concurrent-with-a-limit) of 16 at the concurrent
  level, which Cairo holds itself: the 17th fiber of a thread waits for a
  place, and forty fibers pass. Up to Cairo 0.9.0 there is no limit: there,
  give the connections of a thread a [`Cairo\Pool`](pools.md) with
  `max: 16` or less, or leave PDO OCI taking turns.
- **oci8.** Taking turns, every call waits on the fiber except the goodbye
  of a connection, one round trip: a connection of oci8 is a resource, and
  what a resource does when PHP frees it waits with the thread. At the
  concurrent level the thread **froze, even with a connection for each
  fiber**: Oracle's client takes every session from one pool and waits for
  that pool's lock on the thread. Leave oci8 taking turns: forty fibers
  with a connection each passed that way. PDO OCI did not show this
  freeze. One oci8 connection that fibers share at the concurrent level is
  worse: it never answered, and the server crashed when it was stopped.
- **imap.** Five fibers with a connection each took 9.7 s taking turns and
  2.2 s concurrent, and forty at once passed. PHP's manual says that the
  library behind it is not thread-safe and not meant for thread-safe builds
  of PHP, which Cairo is, and a test on one thread says nothing about two
  threads. A mail library written in PHP uses PHP's streams and needs no
  entry.
- **pecl_http.** Do not load it into a server, whatever the entry. It needs
  raphf, and raphf 2.0.2 has a fault that shows wherever PHP runs on more
  than one thread: each PHP thread frees, when it ends, memory that the
  threads share, so the second thread to end aborts the process. That is
  every stop of the server, and also a [reload](reload.md) and a thread
  that is [recycled](supervision.md). It needs no request and no use of an
  `http\` class, only the two extensions loaded. A [script](cli.md) that
  starts no server has one thread and is not affected. The waits
  themselves were fine: listed, five fibers with a client each took the
  time of one at the concurrent level. PHP's streams and curl do the same
  work with no entry.
- **grpc.** Taking turns, five calls took 1.5 s and the thread was free.
  At the concurrent level the second fiber waited with the thread, 1.2 s
  of the 1.2 s: gRPC's library has threads of its own and waits for them
  under a lock. [`Cairo\Grpc\Client`](grpc.md) runs calls side by side.
- **smbclient and gnupg.** Both keep state that belongs to the thread
  while a call is under way, so two fibers inside at once are not safe:
  neither finished its five requests at the concurrent level. Taking turns,
  every answer was right and the thread was free.

## Extensions that an entry does not help

| Extension | Why | Instead |
|---|---|---|
| rdkafka | librdkafka talks to the brokers on threads of its own, and the PHP thread waits for them on a condition variable. That is not a call Cairo can move to a fiber. Measured: `consume(300)` held the thread for 300 ms at every level, and a `flush()` after producing for about 200 ms | Ask with a timeout of 0 and `Cairo\sleep()` in between, or run the consumer as a script of its own with [`cairo run`](programs.md) |
| event, ev, uv, swoole, openswoole, parallel | They bring an event loop or threads of their own | They are not made to run inside a request of another server |

## Extensions that do not wait

bcmath, gmp, gd, imagick, intl, mbstring, iconv, sodium, zip, zlib, the XML
extensions, xmlrpc, json, apcu, igbinary, msgpack, protobuf and yaml
compute, or read and write memory. apcu and xmlrpc were measured, and
nothing in them waited. There is no wait to move, and an entry changes
nothing. A long piece of work in one of them (resizing an image, hashing a
password) holds the thread: give it to [`offload()`](concurrency.md).

## Extensions that were not run

- **memcache, zmq, stomp, mosquitto, zookeeper.** Their current releases
  do not compile with PHP 8.5.
- **couchbase, cassandra, ibm_db2, PDO Informix.** They need a cluster or
  a server that was not at hand.
- **Sessions** (`session_start()`) need no entry of yours: each request has
  its own [in every mode](modes.md#sessions-in-fiber-mode), and the wait for a
  session's file is on the fiber (from 0.21; before, fiber mode refused
  sessions).

## What no entry covers

- **A name lookup that the library makes itself** (`getaddrinfo()`) is not
  one of the calls Cairo defines. Where lookups are slow, give the library
  an address.
- **A persistent connection** is one connection for all requests of a
  thread. At the concurrent level that is a shared connection.
- **An object that the garbage collector frees.** A library that says
  goodbye to its server when PHP frees the connection's object waits on the
  fiber, as its functions do, where the entry names the extension. Not when
  the object was part of a cycle and PHP's garbage collector frees it: no
  fiber can run in the middle of a collection, so that goodbye holds the
  thread for one round trip. On a local network that is a fraction of a
  millisecond. The same goes for an object that is freed while its fiber
  is being ended, and for what a resource does when it is freed.
- **A lock of the library's own.** Some client libraries keep a lock
  while they wait for the server. At the concurrent level the second fiber
  then waits for that lock with the whole thread, and the first can never
  come back to release it: the thread is frozen. Measured with a
  connection that fibers share for ldap and for SQL Server (odbc, sqlsrv,
  PDO sqlsrv), and for oci8 even with a connection each. Taking turns, no
  two fibers are inside, and none of them froze. So give each fiber a
  connection of its own, from a [pool](pools.md) where they are costly to
  open, and leave the extension taking turns where fibers must share one
  or where its row says so. Cairo does not make such a lock wait on the
  fiber. A trial that did was measured against these libraries: a shared
  sqlsrv connection and a shared LDAP handle then worked, one call at a
  time, but Microsoft's ODBC driver, a shared oci8 connection, grpc and
  rdkafka did not change, because their waits are not a lock that the
  binary can stand in front of.
- **A stream that an extension hands to PHP**, such as an ssh2 channel, is
  read by PHP's own stream functions. Where the extension is
  `concurrent: true`, those reads and writes wait on the fiber. Where it
  takes turns they hold the thread: PHP does not know whose stream it has
  until the library is in the middle of its call, which is too late to
  wait for a turn.

## Testing an extension yourself

A route that sends many fibers into the extension at once, each with a
connection of its own, and a fiber aside that measures whether the thread
ever stood still:

```php
use function Cairo\{all, async, await};

Config::threads(1);
Config::nonBlocking(['memcached'], concurrent: true);

$http->get('/try', function () {
    $stall = 0.0;
    $done = false;
    $watch = async(function () use (&$stall, &$done) {
        $last = hrtime(true);
        while (!$done) {
            Cairo\sleep(0.005);
            $now = hrtime(true);
            $stall = max($stall, ($now - $last) / 1e6 - 5);
            $last = $now;
        }
    });
    $start = hrtime(true);
    $wrong = array_filter(await(all(array_map(fn (int $i) => async(function () use ($i) {
        $cache = new Memcached();          // a connection of its own
        $cache->addServer('cache', 11211);
        $cache->set("try-$i", $i);
        return $cache->get("try-$i") !== $i;
    }), range(1, 40)))));
    $done = true;
    await($watch);
    return Response::json([
        'ms' => (hrtime(true) - $start) / 1e6,
        'thread_stood_still_ms' => $stall,
        'wrong_answers' => count($wrong),
    ]);
});
```

The calls must take long enough to overlap, so point it at a server that is
far away, or put a proxy that delays in between. Then look for three
things:

- **The time** is about that of one fiber alone, not 40 times it.
- **The thread never stood still** for more than a few milliseconds.
  [`detectBlocking()`](blocking.md) reports the same from the server's side.
- **No answer is wrong**, and none fails with
  `socket is already in use by another fiber`. The server's log names the
  function when that happens in a listed extension: `two fibers of a PHP
  thread wait on one connection`.

Run it many times, and with the calls your app really makes. A test that
passes is evidence and not proof: a lock that the library takes on a rare
path will not show. That is why an entry takes turns unless it says otherwise, and why it
can name [one function](nonblocking.md#one-function-at-a-level-of-its-own)
that you have tested while the rest of its extension takes turns.

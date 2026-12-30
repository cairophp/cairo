# Blocking, in pictures

PHP developers rarely had to think about blocking: under PHP-FPM every
request has a worker to itself. Cairo runs many requests on one PHP thread,
so it matters what a request does while it waits. This page goes through
every case, one picture at a time. Press play on a picture, or step through
it: the code is on the left, and what happens to the thread is on the right.

In each picture a request is a coloured token. A dashed token **waits and
leaves its thread free**. A token with a red outline and a lock **blocks: it
holds its thread**, and the thread's lane turns red.

## 1. What "blocking" means

A blocking call is one that does not return until something outside your
code has happened: the database answered, the file lock is free, the child
process ended. Until then the thread that made the call sleeps.

**Illustration: Blocking, as PHP has always done it: a worker for each request.** On the site this is animated; these are its code and its steps.

`report.php, under PHP-FPM`:

```php
<?php
$pdo = new PDO(DSN, USER, PASS);
$rows = $pdo->query('SELECT SLEEP(1)');  // 1 s
echo 'done';
```

1. Under PHP-FPM a worker runs one request from its first line to its last. Three requests arrive and there are two workers: A and B start, and C waits for a free one.
2. Each query asks the database and then waits for the answer inside a C library. That is a blocking call: the worker sleeps until the answer comes, and can do nothing else.
3. C still waits, although both workers use no CPU at all. To serve more requests that wait, PHP-FPM needs more workers, and each is a process with its own memory.
4. After one second A and B are answered, and only now does C get a worker.
5. C took two seconds for one second of work. You never had to think about blocking in PHP, because a worker was yours alone: the only cost was the number of workers.

## 2. Why it matters on a shared thread

Cairo's default mode gives every request a fiber, and the fibers of many
requests share a PHP thread. A wait that suspends only its fiber costs
nothing. A wait that blocks takes the thread from all of them.

**Illustration: A shared thread: one blocking call stalls every request on it.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::threads(1);

$http->get('/orders', function () use ($pdo) {
    return Response::json($pdo->query(SQL));   // 20 ms
});
$http->get('/cart', function () use ($cache) {
    return Response::json($cache->get('cart')); // 300 ms
});
```

1. On Cairo many requests share one PHP thread, each in a fiber of its own. A and B ask MySQL, which Cairo hooks: their fibers park, and the thread is free at once.
2. C calls an extension that Cairo was not told about. Its C library waits for its server the way it always has: with the thread.
3. MySQL answers A and B after 20 ms. Their fibers are ready, but the thread is asleep inside C's call and cannot run them. D arrives and waits too.
4. C's answer comes after 300 ms. The thread wakes, and only now do A, B and D go on: 300 ms for requests that needed 20.
5. This is why blocking matters on Cairo and never did under PHP-FPM: a blocking call takes the thread from every request on it. So every wait has to suspend its fiber alone.

This is about the default mode, fibers. In [isolated mode](isolated-mode.md)
and [classic mode](classic.md) a thread runs one request at a time, so a
blocking call stalls only its own request, as under PHP-FPM.
[Concurrency in each mode](modes.md) has a picture for each.

## 3. Three things can hold a thread

**Illustration: Three things can hold a thread, and what answers each.** On the site this is animated; these are its code and its steps.

`three handlers`:

```php
// 1. a wait in a function Cairo hooks
sleep(1); $pdo->query(SQL); curl_exec($ch);

// 2. a wait inside a C extension
$client->get('key');

// 3. no wait at all: the CPU works
password_hash($secret, PASSWORD_BCRYPT, ['cost' => 14]);
```

1. A waits in a function that Cairo hooks: `sleep()`, streams, curl, PDO MySQL and PostgreSQL. Its fiber parks and the thread is free. There is nothing for you to do.
2. B waits inside a C extension that opens its own sockets. The ones Cairo has measured (memcached, amqp, the MongoDB driver) are on its list once they are loaded. This one is not, so its wait blocks and holds the thread.
3. Name the extension once, with `Config::nonBlocking([...])`, and the same wait parks the fiber like a hooked one.
4. C does not wait at all: it computes, inside one call of a C function. A fiber gives way between two lines of PHP, never inside such a call, and no hook can change that.
5. Send such work to `offload()`. It runs on threads of its own, and the request's fiber parks until the result is back.
6. `detectBlocking()` tells you which of the three you have: it logs the request that held its thread, and for a C extension the function to list.

| What the request does | Examples | On its own | What you do |
|---|---|---|---|
| Waits in a function Cairo hooks | `sleep()`, streams, curl, PDO MySQL and PostgreSQL, DNS | The fiber waits, the thread is free | Nothing |
| Waits in a function on Cairo's own list | `shell_exec()`, `proc_open()` pipes, `stream_select()`, `flock()`, `fsync()` | The fiber waits, the thread is free | Nothing |
| Waits inside a C extension that Cairo lists | memcached, amqp, the MongoDB driver, ext-sockets, a PDO driver such as dblib | The fiber waits, the thread is free | Nothing |
| Waits inside another C extension | one of your own, a PECL extension that Cairo has not measured | Blocks the thread | Name it in [`nonBlocking()`](nonblocking.md) |
| Computes in PHP code | a long loop over rows, building a report | Gives way to the thread's other requests every 5 ms ([time slices](time-slices.md)), and still uses the thread's CPU | Send long work to [`offload()`](concurrency.md) |
| Computes inside one call of a C function | `password_hash()`, image work, a big `json_encode()` | Holds the thread | Send it to [`offload()`](concurrency.md) |

## 4. Waits that Cairo hooks

Cairo replaces the waits of PHP's own functions with waits of the fiber.
This is on from the start and covers most of what a web request waits for.
[Runtime hooks](runtime-hooks.md) has the list.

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

## 5. Waits inside a C extension

An extension such as memcached brings a C library that opens its own
sockets and waits on them by calling the operating system's C library.
Cairo cannot hook every such library, so it defines those waiting calls
itself and decides, call by call, whether the fiber can wait in the
thread's place. The extensions that Cairo has measured are
[on its list](nonblocking.md#extensions-that-are-listed-once-they-are-loaded)
once they are loaded. For another, one line names it:

```php
Config::nonBlocking(['myextension']);
```

**Illustration: A listed extension: how its wait leaves the thread.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::nonBlocking(['memcached']);

$http->get('/item', function () use ($cache) {
    $item = $cache->get('item:42');
    return Response::json($item);
});
```

1. `get()` runs libmemcached, a C library. It sends the question on a socket of its own and calls `recv()` to wait for the answer.
2. The `recv()` it reaches is Cairo's: the binary defines the C library's waiting calls itself. Cairo first asks which PHP function is running, and `Memcached::get` is on the list.
3. It reads without waiting. The answer is not there yet. A plain `recv()` would now put the thread to sleep.
4. Cairo parks the fiber instead, and the thread's epoll watches the library's socket. The thread is free.
5. Another request runs on the same thread in the meantime.
6. The server answers. The epoll reports the socket, and the fiber wakes where it left off, inside `recv()`.
7. Now the read succeeds, and `recv()` returns the bytes as the blocking call would have. libmemcached noticed nothing, and not a line of the extension changed.
8. The same happens for `poll`, `select`, `send`, `connect`, `accept`, `read`, `write`, `epoll_wait`, the sleeps and `waitpid`, in any extension you list.

### Taking turns

A C library was written for a world where its calls block, so on one thread
it never saw a second call begin before the first had returned. Taking turns
keeps that true.

**Illustration: Taking turns: one fiber of a thread inside the extension at a time.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::nonBlocking(['memcached']);   // takes turns

$http->get('/item', function () use ($cache) {
    return Response::json($cache->get('item'));
});
$http->get('/ping', fn () => Response::text('pong'));
```

1. An extension you list takes turns unless you say otherwise. A enters `Memcached::get()`, and its wait parks the fiber, inside the extension.
2. B calls the same extension on the same thread. A is still in the middle of its call, so B waits at the gate. A C library may keep something between two steps of one call that a second call would overwrite.
3. Neither of them holds the thread. A `/ping` runs and is answered while both wait.
4. A's answer arrives after 100 ms. A leaves the extension, and the gate lets B in.
5. B is answered at 200 ms. On this thread the library saw one call at a time, exactly as it did when its calls blocked. That makes this level safe for any extension, with no review.

### A gate for each connection

With `perConnection: true` the fibers take turns on each connection
instead of in the whole extension. Requests with a connection of their own
wait at the same time, and a connection that requests share still sees one
call at a time. Objects that are one connection (a statement and its
result, a channel and its queue) share its gate. It is the level Cairo
gives an extension by itself wherever it was measured right.

### Concurrent, when you know the extension

**Illustration: concurrent: true: fibers inside together, a connection each.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::nonBlocking(['memcached'], concurrent: true);

$http->get('/item', function () {
    $cache = new Memcached();           // its own
    $cache->addServer('cache', 11211);
    return Response::json($cache->get('item'));
});
```

1. With `concurrent: true` there is no gate. A, B and C are inside the extension at the same time, each parked on a connection of its own.
2. All three are answered after 100 ms. Taking turns would have needed 300.
3. What you promise in return: the extension holds no lock, and nothing of the thread, across a wait. One that does freezes the thread when a second fiber enters it.
4. And each fiber needs its own connection. Two that wait on one raw socket are refused with an error, `socket is already in use by another fiber`, because their answers would mix.
5. If you do not know the extension that well, leave it taking turns.

### What the levels cost, side by side

Every level frees the thread. They differ only in whether calls into that
one extension can overlap on a thread. The picture shows the two ends:
taking turns and `concurrent: true`. A gate for each connection is as fast
as the second with a connection for each request, and as safe as the first
on a shared one.

**Illustration: The same three requests, taking turns and concurrent.** On the site this is animated; these are its code and its steps.

`server.php, taking turns`:

```php
Config::nonBlocking(['memcached']);
```

`server.php, concurrent`:

```php
Config::nonBlocking(['memcached'], concurrent: true);
```

`the handler, the same for both`:

```php
$http->get('/report', function () {
    $cache = new Memcached();   // its own connection
    $cache->addServer('cache', 11211);
    return Response::json($cache->get('report'));
});
```

1. Six requests ask memcached for a report that takes 300 ms. A, B and C run where memcached takes turns: A is inside, B and C wait at the gate. X, Y and Z run where it is concurrent: all three are inside at once.
2. After 300 ms the server has answered. Concurrent, that is all three requests. Taking turns, it is A alone, and now B goes in.
3. B is answered at 600 ms, and C goes in.
4. C is answered at 900 ms. Three calls of 300 ms, one after the other, are 900 ms. That is the whole difference between the two levels: how long calls into this one extension wait for each other.
5. What does not differ: in both rows the thread was never held, and every request that does not use memcached ran at once. Taking turns only makes this extension's calls queue.

That difference shows only when a call waits long and many requests make
it.

**Illustration: When taking turns costs nothing, and when it costs a lot.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::nonBlocking(['memcached']);   // takes turns

$http->get('/user', function () use ($cache) {
    return Response::json($cache->get('user')); // 1 ms
});
$http->get('/report', function () use ($cache) {
    return Response::json($cache->get('big'));  // 300 ms
});
```

1. A call that takes a millisecond is inside the extension for a millisecond. A asks for a user at 0 ms.
2. A is answered at 1 ms. B arrives at 4 ms and finds the gate open. Fast calls rarely meet, so taking turns costs nothing you could measure, and `concurrent: true` would gain nothing.
3. A call that waits long is another matter. C asks for a report that takes 300 ms.
4. D and E arrive while C waits, and stand at the gate with nothing to do. The last of them is answered after 900 ms. This is where `concurrent: true` pays: slow calls, made by many requests.
5. A rule of thumb: multiply the time of one call by the calls a thread makes in a second. 2 ms x 100 is 0.2, and the gate is mostly open. 300 ms x 5 is 1.5: more than fits, the queue grows, and deadlines end the requests at its back.

### A lock that outlives a call

Taking turns orders calls. A database transaction keeps its lock between
calls, and that is the one case where two requests on a thread can wait for
each other.

**Illustration: Taking turns, and a lock that outlives a call.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::nonBlocking(['pdo:sqlite']);   // takes turns
```

`request A`:

```php
$db->beginTransaction();   // takes the write lock
$rate = $rates->fetch();   // an HTTP call, 300 ms
$db->exec($insert);
$db->commit();
```

`request B, on the same thread`:

```php
$db->exec($update);        // needs the write lock
```

1. A begins a transaction, which takes the database's write lock. That call returns, so nobody is inside the extension. A goes on to an HTTP call and waits for it.
2. B, on the same thread, writes to the database. The lock is A's, so B waits for it inside the extension, where SQLite asks again until its busy timeout.
3. A's HTTP call is done. A wants to write and commit, but B is inside, so A waits at the gate. Now A waits for B to come out, and B waits for A to commit.
4. Nothing moves until B's timeout ends its call. B fails with `database is locked` after 2 s, and only then can A commit.
5. Taking turns orders calls, and this lock outlives a call. Keep other waits out of a transaction, or make the driver `concurrent: true` with a connection for each request: there B simply waits its 300 ms.

### One function at a level of its own

**Illustration: One function at a level of its own.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::nonBlocking(['sockets']);    // takes turns
Config::nonBlocking(['sockets:socket_read'],
    concurrent: true);                // this one does not

socket_write($socket, $question);
$answer = socket_read($socket, 4096);   // the long wait
```

1. An entry can name one function. Here ext-sockets takes turns, and `socket_read()`, the call that waits long, is concurrent.
2. A and B call `socket_read()`, each on a socket of its own. They follow the function's own entry: both wait at once, and no gate is in their way.
3. C and D call `socket_write()`, which no entry names. It follows the extension's entry: C is inside, and D waits for its turn.
4. The entry that names a function always counts for that function. Which of the two lines comes first makes no difference.
5. Use it for the one call of an extension that waits long, when you know that call keeps nothing across its wait and each fiber has a connection of its own. The other functions still never overlap each other.

[Extensions and other waits without a hook](nonblocking.md#which-level-to-choose)
has the table of the levels and the rule of thumb, and
[Which level each extension can take](extension-levels.md) lists PHP's
extensions.

## 6. Waits that need no line: processes and locks

PHP's own functions for child processes, `stream_select()` and file locks
are on Cairo's list from the start.

**Illustration: A child process: its pipes and its exit, with nothing declared.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
$http->get('/pdf', function () {
    $pdf = shell_exec('wkhtmltopdf page.html -');
    return Response::text($pdf);
});
```

1. `shell_exec()` starts the command and reads its output from a pipe. You declare nothing for this: PHP's own process and stream functions are on Cairo's list from the start.
2. The pipe is empty while the command works. The read parks the fiber, and the thread's epoll watches the pipe.
3. The thread runs other requests in the meantime.
4. The command writes its output and exits. The fiber reads it, and waits for the exit status the same way.
5. The same goes for `exec()`, `system()`, `passthru()`, the pipes of `proc_open()`, `proc_close()` and `stream_select()`. A write to a pipe that is full waits on the fiber too.

A lock or a sync has no socket that could tell the thread when to go on.
For a lock, the fiber asks again every few milliseconds until it is free.
For a sync, Go makes the call while the fiber waits.

**Illustration: A file lock: nothing to watch, so the fiber asks again.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
$http->post('/report', function () {
    $f = fopen('/data/report.lock', 'c');
    flock($f, LOCK_EX);     // a cron job holds it
    writeReport();
    flock($f, LOCK_UN);
    return Response::text('written');
});
```

1. `flock()` first asks for the lock without waiting. A lock that is free is taken at once, with no detour.
2. Here a cron job holds it. A lock is not a socket: the kernel has no way to tell an epoll that it has become free, and no way to end a wait for it.
3. So nothing waits in the kernel. The fiber parks for a moment and asks again, a little later each time.
4. The thread runs other requests in the meantime.
5. The cron job is done. The fiber's next try gets the lock, 16 ms later at most, and it writes.
6. A record lock of `fcntl()` and a System V semaphore wait the same way, and a request that gives up at its deadline leaves nothing behind. `fsync()` and `fdatasync()` have nothing to ask again: Go makes those calls while the fiber waits.

## 7. When a deadline ends a wait

A wait on the fiber is under the request's [context](context.md), so a
deadline or a cancellation ends it. Cairo then makes sure that the answer
to the abandoned question is never read as the answer to the next one.

**Illustration: A deadline ends the wait, and the old answer is never read.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
$http->get('/item', function ($r, $ctx) use ($cache) {
    try {
        $v = $ctx->withTimeout(0.5)->run(
            fn () => $cache->get('slow'));
    } catch (DeadlineExceeded) {
        return Response::text('later', 503);
    }
    return Response::json($v);
});
```

1. The call runs under a context with half a second left. Its wait parks the fiber as always.
2. Half a second passes and no answer has come. The context ends and wakes the fiber.
3. The library's call fails, and `DeadlineExceeded` is thrown in your code. The request answers without the value, on time.
4. Cairo also shuts the library's socket down. The server is still working on the old question, and its late answer would otherwise be read as the answer to the next call.
5. So the connection's next call fails cleanly instead of returning someone else's data. The same holds for a stream, a database connection and a socket of ext-sockets: open a new one for what follows.

## 8. Work that does not wait

A fiber that computes in PHP code gives way to the thread's other requests
at the end of each [time slice](time-slices.md), 5 ms by default, so it
does not keep them waiting. It still uses its thread's CPU, and one long
call of a C function cannot be interrupted at all. Move such work to the
offload pool, which has threads of its own.

**Illustration: CPU work on the offload threads.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::threads(1);
Config::offloadThreads(2);

$http = new Server(':8080');
$http->post('/signup', function (Request $r) {
    $form = $r->form();
    $hash = offload('password_hash',
        $form['password'], PASSWORD_ARGON2ID);
    saveUser($form['email'], $hash);
    return Response::json(['ok' => true], 201);
});
$http->get('/ping', fn () => Response::text('pong'));
```

1. A sign-up arrives and runs on thread 1.
2. `offload()` serializes the job and queues it straight into the inbox of the offload thread with the least to do. Only the request's fiber waits.
3. A `/ping` comes in while the hash computes on another thread, so thread 1 runs it at once.
4. `/ping` is answered without waiting for the hash.
5. The result goes straight back to thread 1's inbox and wakes the fiber.
6. The sign-up is answered. An empty job costs about 35 µs, so `offload()` is for work that takes longer than that.

## 9. Finding what blocks

Turn the detector on in development. It reports a request that held its
thread, and for a C extension it names the function to list.
[Finding blocking code](blocking.md) has the details.

**Illustration: Finding the call that blocks, and listing it.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::detectBlocking(0.1);
Config::blocking(['sockets']);      // taken out in step 5

$http->get('/feed', function () use ($sock) {
    socket_write($sock, "next\n");
    return Response::text(socket_read($sock, 4096));
});
```

1. `socket_read()` waits for its peer. `blocking()` took ext-sockets off Cairo's list here, so it stands for an extension that is not listed: the wait holds the thread.
2. B arrives for the same thread and has to wait behind it.
3. Go sees the thread busy past the threshold. The time went by inside one of the C library's waiting calls, so Cairo knows which PHP function made it.
4. The log names the function, its extension and the call. For an extension of your own, that name is what goes in `nonBlocking()`.
5. With ext-sockets on the list again, the same read parks its fiber and B runs at once. Nothing is logged, because nothing held the thread.

## The short version

- A request that waits in PHP's own functions never blocks its thread.
- A C extension with its own sockets that Cairo has measured does not
  block either: it is listed once it is loaded. Another blocks until you
  name it in `nonBlocking()`. Named, it takes turns, which is safe for any
  extension.
- `perConnection: true` lets requests with a connection of their own
  overlap, for an extension that keeps nothing for the whole thread.
- `concurrent: true` is a promise about the extension: no lock across a
  wait, and a connection for each fiber. It is faster only where calls into
  that extension wait long and many requests make them.
- CPU work goes to `offload()`. What is left of it in a request is cut
  into [time slices](time-slices.md).
- `detectBlocking()` tells you what is left.

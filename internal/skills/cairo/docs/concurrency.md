# Concurrency API

A task is a fiber of its own on the PHP thread of its request, as a
goroutine is in Go. `go()` starts one and returns nothing. The task sends
what it found on a `Channel`, and a `WaitGroup` waits for the tasks:

```php
use Cairo\Channel;
use Cairo\Sync\WaitGroup;
use function Cairo\go;

$found = new Channel(count($ids));          // room for every result
$wg = new WaitGroup();
foreach ($ids as $id) {
    $wg->go(function (int $id) use ($found) {
        $found->send([$id, fetchPrice($id)]);
    }, $id);
}
$wg->wait();                                // as long as the slowest task
$found->close();
foreach ($found as [$id, $price]) {
    // ...
}
```

`go($fn, ...$args)` runs `$fn` until its first wait and then returns. The
task runs under a child of the current [context](context.md), so it has
the request's deadline and values, and what it waits for is canceled when
the request ends. Size the channel for every result, or receive while the
tasks run: a task that sends on a full channel waits for a receiver.

## Waiting for tasks

| | Like Go's | What it does |
|---|---|---|
| `Cairo\Sync\WaitGroup` | `sync.WaitGroup` | `go($fn, ...$args)` starts a task that the group counts, and `wait()` returns when every counted task has ended. `add($n)` and `done()` count by hand, for work that `go()` of the group did not start: a task that it started is counted down when it ends, and a count below zero fails the task that counted |
| `Cairo\Sync\Group` | `errgroup.Group` | Its tasks succeed or fail together: the first exception that leaves one cancels the others, and `wait()` throws it. `limit($n)` runs at most `$n` at a time |

```php
use Cairo\Sync\Group;

$group = (new Group())->limit(8);           // at most 8 at a time
foreach ($urls as $url) {
    $group->go(fn () => $pages->send(fetch($url)));
}
try {
    $group->wait();
} catch (FetchFailed $e) {
    // the first failure; the other tasks were canceled
}
```

A group's tasks run under the group's own context (`$group->context()`),
which is canceled at the first failure and when `wait()` returns. Both
classes belong to the PHP thread that made them, as their tasks do.

## When a task fails

There are two kinds of error, and each has its place:

- **An error you expect** (no such product, a service that answered 503) is
  caught in the task and sent on the channel, as a value. The code that
  receives decides what it means.
- **An exception that leaves a task** is a bug or a failure that nobody
  planned for. Cairo writes it to the log and ends the request: the wait
  the request is in (a channel, a `wait()`, a query), and every later one,
  throws `Cairo\Context\TaskFailed`, whose `getPrevious()` is the task's
  exception. With nothing caught, the answer is a 500.

```php
use Cairo\Context\TaskFailed;

try {
    $wg->wait();
} catch (TaskFailed $e) {
    $cause = $e->getPrevious();             // what the task threw
    // The request's context has ended: waits for cleanup go under
    // $ctx->withoutCancel(2.0)->run(...)
    return Response::json(['error' => 'try again'], 503);
}
```

So a request never answers as if all was well after one of its tasks died
without a word. What does not end a request:

- A task of a `Group`: the group takes the exception and `wait()` throws
  it, so use a `Group` where the caller handles the failure and goes on.
- A task that was canceled or is past its deadline (it ends with its own
  context's exception): it has not failed.
- A task under [`withoutCancel()`](context.md): the context that ends is
  that one, with what waits under it, and not the request's.
- A task that still runs when its request was answered: its exception is
  only in the log.

Two limits: a call into Go that is under way when a task fails (a gRPC
client's call, a native function that waits) runs to its end first, and its
fiber gets `TaskFailed` at its next wait. And in [classic mode](classic.md)
PHP's own functions wait with the thread, as under PHP-FPM, so there only
Cairo's waits (`Cairo\sleep()`, channels, the groups) are told.

## When tasks wait for one another

A Go program whose goroutines all wait for one another ends with "all
goroutines are asleep". Cairo says the same of a request:

```php
$prices = new Channel(2);
$wg = new WaitGroup();
$wg->go(fn () => $prices->send(price($a)));
$wg->go(fn () => $prices->send(price($b)));
$wg->add();                                // one more, and nobody calls done()
$wg->wait();                               // would wait for ever
```

When every task of a request sleeps, and nothing in the server can wake one
of them any more, each of their waits throws `Cairo\Context\Deadlock` a
second or two later. With nothing caught the answer is a 500, and the log
names the request and each place where a task waits:

```
cairo: deadlock: all tasks of GET /prices are asleep, and nothing can wake
them. They wait in Cairo\Sync\WaitGroup->wait() at /app/server.php:41.
Each wait throws Cairo\Context\Deadlock.
```

The usual causes are an `add()` with no `done()`, a full channel that nobody
receives from, a `foreach` over a channel that nobody closes, two locks that
two tasks take in opposite orders, and tasks that `await()` each other.

This is no timeout and no guess: Cairo looks at who still has the channels,
locks and tasks that the request waits for. So it says nothing where there
may be a way out, and such a wait ends with the request's deadline, as
before:

- a channel or a lock in a static property, or one that another request has;
- a wait with a limit of its own (`withTimeout()`, the timeout of a
  `select()`);
- a [channel](#a-channel-for-every-thread) or a
  [lock](#locks-for-the-whole-server) shared by a name, and a `Cond`;
- some tasks of a request that are stuck while another one still works or
  waits for a query: they are looked at once that one sleeps too;
- the script's own code in [classic mode](classic.md).

It is always on and needs no setting. A script that is stuck this way ends
with an error too.

## async() and await()

The older way to start a task still works. `async()` returns a `Task` that
holds the result, and `await()` returns it or throws what the task threw,
which ends no request:

```php
use function Cairo\{all, async, await};

[$a, $b] = await(all([
    async(fn () => fetchUser($id)),
    async(fn () => fetchOrders($id)),
]));
```

## Channels

`Cairo\Channel` passes values between fibers on the same PHP thread, as Go
channels do. `new Channel()` is unbuffered: `send()` waits for a receiver.
`new Channel(10)` buffers ten values. `select()` waits on several channels at
once:

```php
use Cairo\Channel;
use function Cairo\{go, select};

$jobs = new Channel(100);
go(function () use ($jobs, $ids) {
    foreach ($ids as $id) {
        $jobs->send($id);
    }
    $jobs->close();
});
foreach ($jobs as $id) { /* until closed and drained */ }

[$key, $value, $ok] = select([
    'job'  => $jobs,                // receive
    'out'  => [$results, $row],     // send
    'done' => $ctx->done(),         // closed when the request's context ends
], timeout: 0.5);                   // [null, null, false] after 0.5s; 0 never waits
```

A case is a channel, which receives, or `[$channel, $value]`, which sends;
its key names it in the answer. When several cases can go, one of them is
taken at random, as in Go, from a sequence of Cairo's own: `select()` draws
nothing from `mt_rand()`, so a script that seeds it gets the same numbers
with a `select()` in between.

A waiting fiber is suspended, not the thread, and the thread keeps the wait
itself: a `sleep()` or a hand-over between two fibers costs about a
microsecond, and fibers that sleep until the same moment wake in the order
they went to sleep. The wait also ends when the
request's context ends: with `$ctx->done()` among the cases, select() returns
that case; otherwise it throws `Context\DeadlineExceeded` or
`Context\Canceled`. After `close()`, receivers get what is buffered, then
`recv()` throws `Channel\Closed` (select() returns `ok` false), and `send()`
throws `Channel\Closed`. `trySend()` and `tryRecv()` never wait. Values stay
in PHP and are not copied, so such a channel is one PHP thread's:
[`Channel::named()`](#a-channel-for-every-thread) is the channel that every
thread shares.

## Locks

The tasks of a PHP thread run one at a time and change places only at a
wait. Code with no wait in it runs in one piece and needs no lock. A lock is
for a step that waits in the middle: read a value, wait for a query or an
HTTP call, write the value back. `Cairo\Sync` has Go's:

```php
use Cairo\Sync\{Cond, Mutex, Once, Semaphore};

$lock = new Mutex();
$limit = new Semaphore(8);

$http->get('/token', function () use ($lock, $tokens): Response {
    // without the lock, every request that finds the token expired
    // asks for a new one
    $token = $lock->with(function () use ($tokens): string {
        if ($tokens->expired()) {
            $tokens->refresh();          // an HTTP call: the task waits here
        }
        return $tokens->current();
    });
    return Response::json(['token' => $token]);
});

$wg->go(fn () => $limit->with(fn () => fetch($url)));   // 8 at a time
```

| Class | What it does |
|---|---|
| `Mutex` | One task at a time: `lock()`, `tryLock()`, `unlock()`, `with($fn)` |
| `Semaphore($n)` | `$n` permits: `acquire($k = 1)`, `tryAcquire($k)`, `release($k)`, `with($fn, $k)`, `available()` |
| `Once` | `do($fn)` runs `$fn` once for the thread; a task that calls it meanwhile waits for it to end. A function that threw has run, as in Go. `value($fn)` is that for a result: the first call computes it and every call returns it, and a function that threw has not run, so the next call tries again |
| `Cond` | `new Cond(new Mutex())`: with `$cond->mutex` locked, `wait()` unlocks it, waits for `signal()` or `broadcast()`, and locks it again |

A lock that is free costs about 30 ns, and waits are served in the order
they came: a task that asks a semaphore for many permits is not passed over
by those that ask for one, and `tryLock()` and `tryAcquire()` take nothing
while a task waits.

**A lock is never left taken by a task that is gone.** A request that is
stopped at its deadline is unwound with no `finally` run, so prefer
`with()`, or a [`defer()`](#defer) right after `lock()`: both give the lock
back whatever became of the function, the deadline included. And a task that
ends while it holds a lock has it unlocked, and the log says so (`a task ended with a Cairo\Sync\Mutex
locked, which was unlocked for it`): that line is a bug in the code that
locked.

A wait for a lock ends with its context, as every wait does: at the
request's deadline, or when a task of the request failed. For a limit of
its own, wait under a context with one:

```php
try {
    $ctx->withTimeout(0.2)->run(fn () => $lock->lock());
} catch (Context\DeadlineExceeded) {
    return Response::text('busy', 503);
}
```

Whoever has the object can unlock it, as in Go: a task may unlock what its
request locked. `unlock()` of a mutex that is not locked, and `release()`
of more permits than are held, throw a `LogicException`. When the context
ends in `Cond::wait()`, it throws and the mutex is not held.

A lock made with `new` is one PHP thread's. Made in server.php it exists
once in each thread, so it orders the requests of that thread and not those
of another: for a rule that must hold for the whole server, ask for the
lock by a name ([next](#locks-for-the-whole-server)). In classic mode a
thread runs one request at a time, and a lock orders the tasks of that
request. A lock cannot be cloned, serialized or sent to `offload()`. For a
connection that tasks share, use a [pool](pools.md), which also resets it.

### Locks for the whole server

A name makes a lock shared, as it does for a channel: `Mutex::named()`,
`Semaphore::named()` and `Once::named()` are one for every PHP thread of
the server.

```php
use Cairo\Sync\{Mutex, Once, Semaphore};

// one task of the whole server rebuilds at a time
$http->post('/rebuild', function (): Response {
    Mutex::named('rebuild')->with(fn () => rebuildIndex());
    return Response::json(['ok' => true]);
});

// three exports at a time, whichever threads they run on
$http->get('/export/{id}', function (Request $req): Response {
    $file = Semaphore::named('exports', 3)->with(fn () => export($req->param('id')));
    return Response::file($file);
});

// loaded once for the server: one thread runs the function, every thread has the value
$settings = Once::named('settings')->value(fn () => loadSettings());
```

They have the methods of a thread's own lock and its rules: a wait
suspends only its fiber and ends with its context, and `with()` and the end
of a task give a lock back. What differs:

- **The order is strict on one thread only.** The tasks of a thread get the
  lock in the order they came. Between threads, a lock that is unlocked is
  free for whoever comes first, until a thread has waited for about a
  millisecond, which then has it next. So nobody waits for a thread that is
  still waking up, and nobody is passed over for ever.

- **It is released on the thread that took it.** Any task of that thread
  may unlock it; an `unlock()` or a `release()` from another thread throws
  a `LogicException`. Lock and unlock in the same request, or use `with()`.
- **A request that is over holds nothing.** What a request still held when
  it ended is released for every thread, also when a fatal error ended it
  and no code of the app ran any more.
- **Give a wait a timeout** when the request should not wait until its
  deadline:

  ```php
  $ctx->withTimeout(2)->run(fn () => Mutex::named('rebuild')->lock());
  ```
- The first to ask for a semaphore's name decides its permits; asking for
  the name with another number throws a `LogicException`.
- What `Once::named()->value()` returns is copied to the other threads, so
  it must be a value PHP can serialize, and it counts against the
  [shared limits](#shared-by-every-thread). A thread keeps its copy.
- A named mutex has no `Cond`.

A named lock that is free costs about 0.3 µs for a lock and unlock, ten
times a thread's own, and one that another thread holds costs the wake-up
of the thread that waits. Use it where the rule is the
server's: one rebuild, one refresh of a token that every thread uses, a
limit on calls to a service. It is the server's and no more: several
servers behind a load balancer each have their own, and a rule across them
is still the database's (a row lock, a unique key) or Redis'.

## defer()

`defer()` runs a call when the function that it is written in ends, as in
Go. The cleanup stands next to the line that made it necessary:

```php
use Cairo\Sync\Mutex;
use function Cairo\defer;

function writeReport(Mutex $lock, iterable $rows): int
{
    $lock->lock();
    defer($lock->unlock(...));

    $file = fopen('report.csv', 'w');
    defer(fclose(...), $file);

    foreach ($rows as $row) {
        fputcsv($file, $row);
    }
    return (int) ftell($file);              // then fclose(), then unlock()
}
```

It runs however the function ends: by a return, by an exception, by
`exit()`, and also when the request is stopped at its
[deadline](context.md), where PHP runs no `finally` block. That last case
is why it is more than another way to write `try` and `finally`.

- **The last deferred runs first**, and all of them run, also when one
  throws. What one throws leaves the function, with the exception that was
  on its way as its previous.
- **The arguments are taken at the `defer()`**, not when the call runs:
  `defer(fclose(...), $file)` closes this file even if `$file` is another
  one by then.
- **Each function has its own.** What a closure defers runs when that
  closure ends, so a `defer()` inside a task of `go()` runs when the task's
  function ends, and a generator's when it is done or gone. A loop defers
  once for each turn, and all of it runs when the function ends: put the
  body of the loop in a function to clean up at each turn.
- **It cannot change what the function returns.** The value is known before
  the first deferred call runs.
- **What the function holds is still there.** Its parameters and variables
  are let go of after the deferred calls, so an object that only the
  function has runs its destructor after them. At the deadline, at `exit()`
  and in an arrow function they can go before: name in the deferred closure
  what it needs, and it is there on every way out.
- **A deferred call may wait**, and only its task waits with it. Once the
  request was canceled or has passed its deadline, a wait is refused there
  as everywhere, so a cleanup that has to reach another server runs under
  [`withoutCancel()`](context.md#cleanup-after-the-context-has-ended):

  ```php
  defer(fn () => $ctx->withoutCancel(2)->run(fn () => $remoteLock->release()));
  ```

In a request that is being stopped, nobody is left to catch an exception,
so one that a deferred call throws there goes to the log, and the other
calls run. The deferred calls of each function have about 50 ms there for
work that does not wait.

A function that defers nothing pays nothing. PHP's compiler gives a
function that defers a hidden variable for its calls and a `finally` that
runs them, and where PHP runs no `finally` the calls run as that variable
goes. Five limits come with that:

- The call has to be written as one. `defer(...)` as a closure, or the name
  in a variable, throws a `LogicException`.
- Outside every function, a script's `defer()` runs when the script is over.
  In `server.php` it throws a `LogicException`, because nothing ends there.
- A file that is included, such as a view, is no function: what it defers
  outside its own functions runs when the script or the request is over, and
  not when the `include` returns.
- `get_defined_vars()` in a function that defers shows the hidden variable.
- A fatal error (the memory limit) ends the request with no deferred call,
  as it runs no destructor.

`Context::defer()` is something else: it runs a call when the task ends,
which for a request is after its answer was sent. Use `defer()` to give
back what a function took, and `Context::defer()` for work after the
answer. `examples/defer` in cairophp/cairo has a report that locks, writes
and cleans up.

## Shared by every thread

Each PHP thread has its own memory. A static property, a global and an
object made in server.php exist once in each thread, and a request sees
those of the thread it landed on: a counter kept there counts a part of the
requests, and a cache is filled once for each thread. Two classes are the
same for every thread of the server, by a name, and so is a
[channel with a name](#a-channel-for-every-thread):

```php
use Cairo\Sync\{Atomic, Map};

$hits = Atomic::named('hits');      // one integer for the server
$open = Atomic::named('open', true); // a bool; Atomic::named('revenue', 0.0) is a float
$rates = Map::named('rates');       // one map for the server

$http->get('/rate/{of}', function (Request $req) use ($hits, $rates): Response {
    $hits->add(1);
    $of = $req->param('of');
    // one thread fetches the rate, and every thread reads it from then on
    $rate = $rates->load($of) ?? $rates->loadOrStore($of, fetchRate($of));
    return Response::json(['rate' => $rate, 'hits' => $hits->load()]);
});
```

A name makes a thing shared: there is no `new`, and the same name is the
same integer or the same map wherever it is asked for, in server.php, in a
request, in a task or in an `offload()` job.

| Class | What it does |
|---|---|
| `Atomic::named($name, $initial)` | An int, a float or a bool, as Go's `atomic.Int64` and `atomic.Bool`: `load()`, `store($v)`, `add($delta)` (the new value; not for a bool), `swap($v)` (the one before), `compareAndSwap($old, $new)` |
| `Map::named($name)` | A map, as Go's `sync.Map`: `load($key, $default = null)`, `store($key, $value)`, `loadOrStore($key, $value, &$loaded)`, `loadAndDelete($key)`, `delete($key)`, `swap($key, $value)`, `compareAndSwap($key, $old, $new)`, `compareAndDelete($key, $old)`, `range($fn)`, `clear()`, `count()` |

An `Atomic` holds the type of the value it is first asked for with, an int
when it is asked for with none. From then on it takes and gives that type:
a value of another type is a `TypeError` (a float also takes an int), and
asking for the name with a value of another type throws a
`LogicException`. A float is compared bit for bit in `compareAndSwap()`,
so `0.0` is not `-0.0`.

Each call is one step: no other thread's call happens in the middle of it,
and none waits. Two calls are two steps, so a value that is read, changed
and stored again can lose another thread's change in between. `add()` does
it in one step for a number, `loadOrStore()` for a value that is made once,
and for anything else `compareAndSwap()` in a loop, which stores only if
the value is still the one that was read:

```php
do {
    $was = $visits->loadOrStore($page, ['count' => 0]);
    $now = ['count' => $was['count'] + 1];
} while (!$visits->compareAndSwap($page, $was, $now));
```

**A value is a copy.** It is copied into the map and copied out again, so
what `load()` returns is the caller's own: changing it changes nothing in
the map until it is stored. Anything that PHP can serialize is a value (a
closure and a resource are not), and an object comes out as a copy whose
class every thread must be able to load. A key is an int or a string, the
same key as in a PHP array (`'5'` is `5`). Two values are the same, for
`compareAndSwap()` and `compareAndDelete()`, when they are of the same type
and equal: `1` is not `1.0` or `'1'`, and an array is itself only with its
keys in the same order. `range()` walks a copy of the map taken when it was
called, and stops when the function returns `false`.

**It lives as long as the process.** A request that ends leaves its values
there, a [reload](reload.md) of the code keeps them, and a restart begins
with nothing. Nothing leaves a map by itself: delete what is no longer
needed. Another server of the same app has its own, so what several
servers must agree on, and what must outlive a restart, stays in the
database or in Redis.

**It is bounded.** These values are memory outside PHP's `memory_limit`,
and a call that would pass a limit throws:

| Limit | Default | The exception |
|---|---|---|
| Names of one kind | 1,024 | `\OverflowException` |
| A name | 1 to 255 bytes | `\LengthException` |
| One value with its key | 1 MiB | `\LengthException` |
| All values together | 64 MiB | `\OverflowException` |

`Config::sharedLimits(names: 4096, value: '4M', memory: '256M')` names other
limits (each is optional), and so does `shared:` in
[cairo.yml](configuration.md). Call it before the first value is shared:
the limits are set once for the process, and a reload that names others is
[another declaration](reload.md). A name is for a thing the code knows, not
for a piece of a request: a counter for each user is one `Map` with the
user's id as the key, never `Atomic::named("user:$id")`, which makes a
name that stays for every user who ever came.

A call costs about 0.1 µs for an `Atomic` and 0.2 to 0.7 µs for a `Map`,
most of it the way into Go and the copy. That is little beside a query, and
fifty times a PHP array: what one request needs alone stays in its own
variables.

### A channel for every thread

`new Channel()` is one thread's: the tasks of a request pass values on it,
and a request on another thread has no way to it. `Channel::named()` is a
channel that every thread of the server shares:

```php
// Any request sends, and a fiber of any thread receives.
$http->post('/orders', function (Request $req): Response {
    Channel::named('audit', 1024)->send(['order' => $req->json()['id'], 'at' => time()]);
    return Response::json(['ok' => true], 202);
});

$http->get('/audit/next', function (Request $req, Context $ctx): Response {
    $audit = Channel::named('audit', 1024);
    try {
        return Response::json($ctx->withTimeout(5.0)->run(fn () => $audit->recv()));
    } catch (Context\DeadlineExceeded) {
        return Response::text('', 204);
    }
});
```

It is a `Channel` with every method of one: `send()`, `recv()`,
`trySend()`, `tryRecv()`, `close()`, `isClosed()`, `count()` and `foreach`.
Each value is received once, by one fiber of one thread. A wait suspends
only its fiber, as on any channel, and ends with its context: a wait that a
timeout ended took no value. With no capacity a `send()` returns once a
receiver has the value, on whichever thread that receiver runs; with a
capacity it returns at once while there is room, and a full channel holds
its sender back. After `close()` what is buffered is still received, and
then `recv()` throws `Channel\Closed` on every thread.

What differs from a thread's own channel:

- **The first to ask for a name decides its capacity** (0 to 65,536).
  Asking for the name with another capacity is a `\LogicException`, so
  name the capacity once, in a constant.
- **A value is a copy**, as in a `Map`: anything PHP can serialize. What
  is buffered counts against the limits above, so a channel that nobody
  receives from throws `\OverflowException` for its senders once the
  shared memory is full, and does not grow past it.
- **`select()` takes none** (a `\LogicException`). Receive from it in a
  task of its own and pass the value on over a `new Channel()`, which
  `select()` takes.
- **It lives as long as the process.** A reload keeps what is buffered and
  a restart loses it, and a value that a request received before it
  crashed is gone. Work that must not be lost belongs in a queue that
  keeps it (the database, Redis, a broker).
- **Nothing receives by itself.** A value waits until a request or a task
  calls `recv()`.
- **A failed task does not end the wait.** The fiber that waits on a named
  channel learns of a [task that failed](#when-a-task-fails) when its wait
  ends, so give such a wait a timeout.

With room, a send or a receive costs about 0.3 µs, where a thread's own
channel costs 0.02: between the tasks of one request, `new Channel()` is
the one to use. A send or a receive that has to wait costs what a call into
Go costs, a few microseconds, and more when its thread was asleep.

A fiber also gives way without waiting: in fiber mode one that has computed
in PHP code for a whole [time slice](time-slices.md) (5 ms) lets the
thread's other fibers run and goes on after them. `Cairo\keepTurn()` keeps
the calling fiber's turn until its next wait, for the few lines that read a
value the thread's requests share, compute and write it back.

All of this is the scheduler of a PHP thread, and a [script](cli.md) has it
too: the script is the thread's one request. Where none runs, inside an
`offload()` job and in a script's shutdown functions, `go()` and `async()` run
their task to the end before they return (what it throws leaves `go()`),
`offload()` runs the job in place and `sleep()` blocks: the same code works,
one step after the other. A `Channel` that would have to wait there throws a
`LogicException`.

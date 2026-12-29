# Concurrency, context and request state

All of this works in every mode (fibers, isolated, classic) and in scripts:
it is the scheduler of a PHP thread. Where no scheduler runs (inside an
`offload()` job, a script's shutdown functions) `go()` and `async()` run
their task to the end, `offload()` runs in place, `sleep()` blocks, and a `Channel` that
must wait throws `LogicException`.

```php
use Cairo\{Channel, Context};
use Cairo\Sync\{WaitGroup, Group, Mutex, Semaphore, Once, Cond};
use function Cairo\{go, async, await, all, select, sleep, offload};
```

## Tasks

A task is a fiber of its own on this thread, as a goroutine is in Go.
`go()` starts one and returns nothing: the task sends what it found on a
`Channel`, and a `WaitGroup` or a `Group` waits for tasks.

```php
$found = new Channel(count($ids));          // room for every result
$wg = new WaitGroup();
foreach ($ids as $id) {
    $wg->go(function (int $id) use ($found) {
        try {
            $found->send([$id, fetchPrice($id)]);
        } catch (NotFound $e) {             // an error you expect: send it on
            $found->send([$id, null]);
        }
    }, $id);
}
$wg->wait();                                // total time = the slowest task
$found->close();
foreach ($found as [$id, $price]) { /* ... */ }
```

- `go($fn, ...$args)` runs `$fn` until its first suspension, then returns.
  The task runs under a child of the current context (deadline, values)
  and is canceled when its request ends.
- `WaitGroup`: `go($fn, ...$args)` starts a counted task, `wait()` returns
  when all have ended. `add($n)` and `done()` count by hand, as in Go:
  not in a task of `go()`, whose end is counted already (a count below
  zero fails the task, and with it the request).
- `Group` (Go's errgroup): the first exception that leaves one of its
  tasks cancels the others (they run under `$group->context()`) and
  `wait()` throws it. `(new Group())->limit(8)` runs at most 8 at a time.
  Use a `Group` when the caller wants to handle the failure and go on.
- **An exception that leaves a task of `go()` or of a `WaitGroup` ends the
  request.** It is logged, and the wait the request is in (a channel, a
  `wait()`, a query), and every later one, throws `Context\TaskFailed`,
  whose `getPrevious()` is the exception. Uncaught, the answer is a 500. A
  handler can catch it and still answer, with waits for cleanup under
  `$ctx->withoutCancel($s)`. So catch what you expect inside the task and
  send it on the channel. A task that was canceled has not failed; under
  `withoutCancel()` the context that ends is that one, not the request's;
  a task whose request was already answered is only logged. A call into Go that is under way (`Grpc\Client`, a native
  function that waits) ends first, and in classic mode PHP's own blocking
  functions are not told.
- Size the channel for every result, or receive while the tasks run:
  a task that sends on a full channel waits for a receiver.
- **A request whose tasks all wait for one another is ended**: every wait
  throws `Context\Deadlock` after a second or two (a 500 when uncaught),
  and the log says `deadlock: all tasks of GET /x are asleep` with each
  place they wait at. The usual causes: `add()` with no `done()`, a full
  channel that nobody receives from, a channel that is never closed under
  a `foreach`, two locks taken in opposite orders. Fix the code; do not
  catch it. Not seen: `Cond`, channels and locks by a name, and anything a
  static still leads to, so waits on those need a timeout.
- Each task that does I/O needs its **own connection** (a `Pool::get()`
  inside the task gives it one).
- `Cairo\sleep($s)` suspends the fiber and throws when the context ends.
  PHP's own `sleep()`/`usleep()` are hooked too.

`async()` and `await()` are the older way and still work: a `Task` that
holds its result.

```php
[$user, $orders] = await(all([
    async(fn () => fetchUser($id)),
    async(fn () => fetchOrders($id)),
]));                                        // keys are kept
```

- `await($task)` returns the result or rethrows the task's exception, which
  ends no request. `all($tasks)` is a task for all of them.

## Channels and select

```php
$jobs = new Channel(100);                 // new Channel() is unbuffered
async(function () use ($jobs, $ids) {
    foreach ($ids as $id) {
        $jobs->send($id);
    }
    $jobs->close();
});
foreach ($jobs as $id) { /* until closed and drained */ }

[$key, $value, $ok] = select([
    'job'  => $jobs,                      // receive
    'out'  => [$results, $row],           // send
    'done' => $ctx->done(),               // closes when the context ends
], timeout: 0.5);                         // [null, null, false] on timeout; 0 never waits
```

`tryRecv(&$v)`, `trySend($v)` never wait; `recv()` after close and drain
throws `Channel\Closed`. `new Channel()` lives on one thread: values are not
copied and do not cross threads. `Channel::named()` is the one every thread
shares (below).

## Locks: Mutex, Semaphore, Once, Cond

```php
use Cairo\Sync\{Mutex, Semaphore, Once, Cond};

$lock = new Mutex();               // in server.php: one for each PHP thread
$limit = new Semaphore(8);

$http->post('/token', function (Request $req, Context $ctx) use ($lock, $tokens): Response {
    // read, wait, write: without the lock, every request that finds the
    // token expired asks for a new one
    $token = $lock->with(function () use ($tokens): string {
        if ($tokens->expired()) {
            $tokens->refresh();          // an HTTP call: the task waits here
        }
        return $tokens->current();
    });
    return Response::json(['token' => $token]);
});

$wg->go(fn () => $limit->with(fn () => fetch($url)));   // 8 fetches at a time
```

- The tasks of a thread run one at a time and change places only at a
  wait. Code with no wait in it needs no lock. A lock is for a step that
  waits in the middle.
- `Mutex`: `lock()`, `tryLock()`, `unlock()`, `with($fn)`. `Semaphore($n)`:
  `acquire($k = 1)`, `tryAcquire($k)`, `release($k)`, `with($fn, $k)`,
  `available()`. Waits are served in the order they came.
- **Prefer `with()`, or `defer($lock->unlock(...))` right after `lock()`.**
  A request stopped at its deadline runs no `finally`, and both still give
  the lock back. A task that ends with a lock has it unlocked for it, with
  a line in the log: treat that line as a bug.
- A wait for a lock ends with its context (the request's deadline, a
  failed task). For a shorter limit:
  `$ctx->withTimeout(0.2)->run(fn () => $lock->lock())` throws
  `Context\DeadlineExceeded` after 0.2 s.
- `unlock()` of a mutex that is not locked, and `release()` of more than
  is held, throw `LogicException`. One task may unlock what another locked.
- `Once`: `$once->do($fn)` runs `$fn` once for the thread; callers that
  come meanwhile wait for it. A function that threw has run.
  `$once->value($fn)` is that for a result: the first call computes it and
  every call returns it. There a function that threw has NOT run, and the
  next call tries again.
- `Cond`: `$cond = new Cond(new Mutex())`; with `$cond->mutex` locked,
  `while (!ready()) { $cond->wait(); }`; another task changes the state
  and calls `signal()` or `broadcast()`. When the context ends, `wait()`
  throws and the mutex is NOT held.
- **`new` is one thread only.** Each PHP thread has its own object: a lock
  made with `new` in server.php does not hold back a request on another
  thread. For the whole server, ask for it by a name (next), and for
  several servers use the database (a row lock, a unique key).

### For the whole server: named locks

```php
// one task of ALL threads rebuilds at a time
Mutex::named('rebuild')->with(fn () => rebuildIndex());

// 3 exports at a time on the whole server
Semaphore::named('exports', 3)->with(fn () => export($id));

// loaded once for the server; every thread gets a copy
$settings = Once::named('settings')->value(fn () => loadSettings());
```

- `Mutex::named($name)`, `Semaphore::named($name, $permits)` and
  `Once::named($name)` are one for every PHP thread, with the methods
  above. The first to ask for a semaphore's name decides its permits;
  another number throws `LogicException`.
- A wait suspends only its fiber and ends with its context (the request's
  deadline, a failed task). For a shorter limit:
  `$ctx->withTimeout(2)->run(fn () => $lock->lock())`.
- Order: strict among the waits of one thread. Between threads a free lock
  goes to whoever comes first, until a thread has waited about 1 ms, which
  is then next. Do not build on a server-wide order.
- Never left taken: `with()` and a task's end give it back, and a request
  that a fatal error ended has its locks released for every thread.
- **Release on the thread that took it.** `unlock()` and `release()` from
  another thread throw `LogicException`; any task of the same thread may.
- What a named `Once::value()` returns is copied to the other threads: it
  must be a value PHP can serialize, and it counts against the shared
  limits (below). No `Cond` on a named mutex.
- About 0.3 µs for lock and unlock (a thread's own: 0.03). Use a named
  lock where the rule is the server's, and `new` where it is one thread's.
- One server only: for a rule across several servers, lock in the
  database or Redis.
- Not a lock around a connection: use `Pool` for that.

## Shared by every thread: Atomic, Map, a named Channel

```php
use Cairo\Sync\{Atomic, Map};

$hits = Atomic::named('hits');                 // the same integer on every PHP thread
$open = Atomic::named('open', true);           // a bool; Atomic::named('total', 0.0) is a float
$rates = Map::named('rates');                  // the same map on every PHP thread

$http->get('/rate/{of}', function (Request $req) use ($hits, $rates): Response {
    $hits->add(1);
    $of = $req->param('of');
    // one thread fetches, every thread reads it from then on
    $rate = $rates->load($of) ?? $rates->loadOrStore($of, fetchRate($of));
    return Response::json(['rate' => $rate, 'hits' => $hits->load()]);
});
```

- A name makes it shared: `Atomic::named($name, $initial)` and
  `Map::named($name)` are one for the whole server. There is no `new`.
- `Atomic`: `load()`, `store($v)`, `add($delta)` (the new value),
  `swap($v)` (the one before), `compareAndSwap($old, $new)`. It holds an
  int, a float or a bool: the type of the value it is FIRST asked for with
  (an int with none). After that it takes only that type (`TypeError`; a
  float also takes an int), and `named()` with a value of another type
  throws `LogicException`. No `add()` on a bool.
- `Map`: `load($key, $default = null)`, `store($key, $value)`,
  `loadOrStore($key, $value, &$loaded)`, `loadAndDelete($key)`,
  `delete($key)`, `swap($key, $value)`, `compareAndSwap($key, $old, $new)`,
  `compareAndDelete($key, $old)`, `range(fn ($key, $value) => ...)`
  (return `false` to stop; it walks a copy), `clear()`, `count()`.
- Each call is one step, and none waits. Two calls are two steps: to change
  a value by what it is now, loop on `compareAndSwap()`, or use an
  `Atomic` for a number.
- **A value is a copy.** What `load()` returns is yours; changing it
  changes nothing in the map until you `store()` it. Values are anything
  PHP can serialize (no closure, no resource); an object's class must be
  loadable on every thread. Keys are ints and strings, as in a PHP array.
- **It lives for the process**, not for a request: a reload keeps it, a
  restart empties it, and another server of a cluster has its own. Nothing
  leaves a map by itself: `delete()` what is no longer needed. For data
  that must outlive the process or be shared by several servers, use the
  database or Redis.
- **It is bounded**, because it is memory outside `memory_limit`: 1,024
  names of a kind (`\OverflowException`), 1 MiB for a value with its key
  (`\LengthException`), 64 MiB in all (`\OverflowException`). Other limits:
  `Config::sharedLimits(names: 4096, value: '4M', memory: '256M')` before the
  first value is shared, or `shared:` in cairo.yml. Never make a name from
  request data (`Atomic::named("user:$id")`): use one `Map` with the id as
  the key.
- A call costs about 0.1 µs for an `Atomic` and 0.2 to 0.7 µs for a `Map`:
  cheap next to a query, but a plain PHP array is 50 times cheaper for what
  one request needs alone.

```php
// A queue between threads: any request sends, a fiber of any thread receives.
$http->post('/orders', function (Request $req): Response {
    Channel::named('audit', 1024)->send(['order' => $req->json()['id'], 'at' => time()]);
    return Response::json(['ok' => true], 202);
});

$http->get('/audit/next', function (Request $req, Context $ctx): Response {
    try {
        $entry = $ctx->withTimeout(5.0)->run(fn () => Channel::named('audit', 1024)->recv());
    } catch (Context\DeadlineExceeded) {
        return Response::text('', 204);
    }
    return Response::json($entry);
});
```

- `Channel::named($name, $capacity = 0)` is one channel for the whole
  server, with every method of a `Channel`. `new Channel()` stays one
  thread's, and is 15 times cheaper: use it between the tasks of a request.
- Each value is received once, by one fiber of one thread. A wait suspends
  only its fiber and ends with its context: a timeout takes no value.
- With capacity 0 a `send()` returns once a receiver took the value. With
  room it returns at once, and a full channel holds its sender back.
- The first to ask for a name decides the capacity: asking again with
  another is a `\LogicException`. Ask with the same number everywhere (a
  constant).
- A value is a copy, as in a `Map`, and what is buffered counts against the
  shared limits (`\OverflowException` when they are full: a receiver that
  never comes fills the server's memory otherwise).
- `select()` takes no named channel (`\LogicException`): receive from it in
  a task of its own and pass the value on over a `new Channel()`.
- It lives for the process: a reload keeps what is buffered, a restart
  loses it, a value taken by a request that then crashes is gone. For jobs
  that must not be lost, use a real queue.
- A failed task (`TaskFailed`) reaches a fiber that waits on a named
  channel only when its wait ends: give such a wait a timeout.
- Nothing receives by itself: a value is taken only when some request or
  task calls `recv()`.

## Context and deadlines

`Context::current()` (also the handler's second argument) is what the fiber
runs under:

| Method | Use |
|---|---|
| `remaining()`, `deadline()`, `err()`, `throwIfDone()` | inspect the deadline |
| `withTimeout($s)`, `withDeadline($at)`, `withCancel()` | child context; `->run($fn)` runs `$fn` under it |
| `cancel()` | end a child made by the three above |
| `done()` | channel for `select()` |
| `withoutCancel($s)` | child that survives the parent's end, for cleanup (finite `$s`) |
| `value($key)` | values from Go middleware: `request_id`, `traceparent` |

```php
// A shorter budget for one call:
$profile = $ctx->withTimeout(0.3)->run(fn () => $client->get('http://profiles/me'));

// Cancel background work:
$c = $ctx->withCancel();
$task = $c->run(fn () => async(fn () => crawl($urls)));
$c->cancel();                              // its waits throw Context\Canceled

// Cleanup that must still reach a server after a deadline or a client that left:
try {
    $lock = $locks->take('report');
    build($report);
} finally {
    $ctx->withoutCancel(2)->run(fn () => $lock->release());
}
```

A task that must go on after the answer runs under it too:
`go(fn () => $ctx->withoutCancel(30)->run($work))`. A stop, a reload and a
thread that is recycled wait for it (a stop for `--grace` at most), a crash
does not: work that must not be lost goes in a queue. A script of a folder
ends its tasks with the request, and in classic mode the thread waits for
them before its next request.

How the request deadline (`Middleware::timeout()`, gRPC deadline) ends
code:

1. A Cairo wait still waiting throws `Context\DeadlineExceeded` → 504 /
   `DEADLINE_EXCEEDED`.
2. Code that never waits (a CPU loop) is interrupted at its next loop
   iteration or function call with the same exception.
3. Code that catches it and carries on is unwound **50 ms later like
   `exit()`**: no `catch`, no `finally`, destructors run. Only that request
   stops.

A single long C call (huge `preg_match()`, `sort()`) finishes before the
check. A client that leaves ends the request's waits at once with
`Context\Canceled`. A wait on a connection that the context ended **closes
that connection** (the late answer would corrupt the next reader): open a
new one. `PDO::rollBack()` needs no `withoutCancel()`: Cairo gives it 5 s
itself.

## defer(): cleanup next to what needs it

As in Go: `$fn` runs when the function that the call is **written in** ends,
by a return, by an exception, and also when the request is stopped at its
deadline, where PHP runs no `finally`.

```php
use function Cairo\defer;

function export(string $path): int
{
    $lock->lock();
    defer($lock->unlock(...));

    $file = fopen($path, 'w');
    defer(fclose(...), $file);              // arguments are taken now
    // ...
    return $rows;                           // fclose() runs, then unlock()
}
```

- The last deferred runs first, and all of them run even when one throws.
  What one throws leaves the function. None can change the return value.
  The function's parameters and variables are let go of after them. At the
  deadline, and in an arrow function, they can go before: name in `$fn` what
  it needs.
- A closure has its own: a `defer()` inside `$lock->with(fn () => ...)` or a
  task runs when that closure ends, not the function around it. In a loop,
  all of them run when the function ends, not the turn: put the body in a
  function to clean up at each turn.
- Pass a method as a closure, `$this->close(...)`: `[$this, 'close']` is
  refused for a private one.
- After the deadline a cleanup that waits (a remote lock, a rollback of your
  own) needs `defer(fn () => $ctx->withoutCancel(2)->run(...))`, and each
  function has about 50 ms for work that does not wait.
- Call it by its name. `$f = 'Cairo\defer'; $f(...)` and `defer(...)` as a
  closure throw a `LogicException`, as does `defer()` in `server.php` outside
  every function. In a file that is included (a view), a `defer()` outside
  its functions runs at the end of the request, not of the include. Work
  after the response is `Context::defer()`.

## Request state

```php
Context::set('user', $user);                     // this fiber and the tasks it starts
Context::get('user', null);  Context::has('tenant');
Context::getOrSet('db', fn () => $pool->get());
Context::defer(fn () => audit($id));            // when the fiber ends; for a request, after the response is sent
```

Values follow Go's `context.WithValue`: a task sees its parent's values; a
value set in a task stays in the task. Deferred callbacks run last-first.

### Request-local statics

For code that keeps request state in a static you cannot change:

```php
Cairo\RequestLocal::register(Tenant::class, 'current');   // in server.php, before serve()
```

Each request starts with the value the static had when the server started; what it sets is
its own (and its tasks') and is dropped at its end. Any visibility works.
Costs ~15 ns per switch between requests. Unregistered statics stay
shared: find them with `Config::detectLeaks(ignore: ['Vendor\Thing::$cache'])`
(development only; ~3 ms per request on a Laravel app).

### Finding races

```sh
cairo run --race server.php       # or CAIRO_RACE=on, diagnostics.detect_races, Config::detectRaces()
```

Run the app's tests or a load test with requests at the same time against
it, then stop it: it exits with status 66 when it found a race, and the log
has a line for each property:

- `race (stale write)`: a task read a property, another task changed it, the
  first wrote what it made of the old value. Change it in one step (`++`,
  `.=`, `[$key] =`), or hold a `Cairo\Sync\Mutex` from the read to the write;
  a value made once is `Cairo\Sync\Once`.
- `race (another request's value)`: request state in a static, or in `$this`
  of a service that requests share. Use locals, `Context` values,
  `RequestLocal::register()` (a static), or pass it as an argument.

`Config::detectRaces(ignore: ['App\Stock::$left'])` leaves one out. It sees
static properties and the declared properties of objects that more than one
task uses, not globals, function statics or dynamic properties, not two
requests that write one key of an array in a shared property, and only races
that happened while it ran. It cannot see what a value was made of: a read, a
wait and an assignment of an unrelated value is reported as a stale write, so
read the three lines before you change code. PHP's JIT is off with it and a
page takes about twice the CPU: never in production.

### Worlds (framework runtimes)

`Cairo\World` (PHP 8.2+) gives a booted app its own values for every static
property of the app's classes inside `$world->run($fn)`. `World::keep($objects)`
(outside every world) also gives each world its own values for the declared
properties of a booted app's objects, so one booted app serves every request
of a thread, each in its own world. cairophp/laravel is built on this; you
rarely write it by hand. What stays shared in every world: function
`static` variables, globals, dynamic properties, the contents of PHP's own
collections (`ArrayObject`, `SplObjectStorage`, `WeakMap`), and what code did
to the thread (included files, declared functions/constants). Code that
guards a `require` with a static flag re-runs it in the next world: guard
with `require_once`, `function_exists()`, `defined()` instead.

## offload(): CPU work off the request thread

```php
final class Thumbnail implements Cairo\OffloadTask
{
    public function __construct(private readonly string $path, private readonly int $width) {}

    public function run(): string { /* gd work */ }
}

$jpeg = offload(new Thumbnail($upload->path, 300));     // the fiber waits; the thread serves others
$hash = offload('hash', 'sha256', $data);                // a function name
$rows = offload([Report::class, 'build'], $id);          // a static method
```

- Never a closure: the job is serialized to another PHP thread. Its class
  or function must be loaded by `server.php`.
- Pass small inputs (a path, an id), not megabytes.
- An exception comes back as `Cairo\OffloadException` naming the original.
- ~35 µs round trip for a lone job (a few µs each for short jobs that
  follow one another): offload work of milliseconds. Do not offload waits
  (queries, HTTP): they already free the thread.
- `offloadThreads()` defaults to one per core; more does not help. By
  default each runs `server.php` at its first job, which then waits for
  the app's boot there; with a number named they boot as the server starts.
- A PDO transaction left open by a job is rolled back when the job ends.

## Time slices: PHP code that computes

In fiber mode a fiber that has computed for 5 ms of PHP code gives way to
the thread's other fibers and goes on after them, so one request that
computes does not keep the others of its thread waiting. The 5 ms are CPU
time: a thread that waits for a CPU, or sits in one blocking call, has not
computed. A fiber that has had a whole slice goes on with slices a quarter
as long (1 ms at least) until it waits.

```php
Config::timeSlice(0.005);   // the default; 0 turns slices off; 0.001 to 60 seconds
```

`cairo run --time-slice 5ms` and `CAIRO_TIME_SLICE` set the same.

- A slice ends only in PHP code of the app: at a loop's jump, as a function
  begins, after a call returns. Never inside a C function (`usort()`'s
  comparison, `json_decode()`, an image), a class being loaded, an output
  handler, a destructor, or while an error or exception handler that the
  fiber set since its last wait is on. One long C call still holds the
  thread: `offload()` it. A slice that is over inside a short call PHP
  makes by itself (`__get()` on a model) ends once that has returned
  (from PHP 8.4; on 8.3 such a loop can keep its thread for a few slices).
- A slice is not parallelism: the request still uses its thread's CPU.
  `offload()` is what moves work to another core.
- Between two waits other requests of the thread can now run. Code that
  counts on being alone there, on state they share, keeps its turn:

```php
Cairo\keepTurn();                 // no slice ends before this fiber's next wait
$n = Counter::$value;             // read, compute, write: nobody in between
Counter::$value = $n + cost();
```

  Any wait (a query, `sleep()`, `await()`) ends the kept turn. State that
  is one request's own (locals, `Context` values, `RequestLocal`, a world's
  statics) needs none of this.
- PHP's last error of a call (`error_get_last()`, `json_last_error()`,
  `preg_last_error()`, `libxml_get_errors()`, `openssl_error_string()`,
  `DateTime::getLastErrors()`)
  goes with the fiber when its slice ends; settings (`ini_set()`, `bcscale()`, the time
  zone, `libxml_use_internal_errors()`, `mb_internal_encoding()`, `setlocale()`) stay the thread's,
  and a fiber that changed one is not sliced until it waits, so a block that sets one, computes and
  puts it back runs in one piece. After such a block, code that goes on computing for long calls
  `Cairo\sleep(0)` to be sliced again. A persistent connection (`pfsockopen()`) is
  the fiber's from a read or a write until it waits elsewhere.
- A task that `async()` starts runs at once, on the slice of the code that
  started it. A slice can end inside the new task, which then gives way
  while the code that started it goes on: do not count on tasks beginning
  in the order they were started, nor on a task having reached its first
  wait when `async()` returns. Pass a task what it needs and `await()` it.

## Pool: one connection per fiber

```php
$db = new Cairo\Pool(
    fn () => new PDO($dsn, $user, $pass),
    max: 10,                       // per thread
    acquireTimeout: 2.0,           // throws Cairo\PoolTimeout (map to 503)
    maxLifetime: 1800,             // below the server's wait_timeout
    maxIdleTime: 300,
    reset: fn (PDO $pdo) => $pdo->exec('DISCARD ALL'),
);

$pdo = $db->get();                                       // this fiber's; returned when the fiber ends
$n = $db->with(fn (PDO $pdo) => $pdo->query('SELECT 1')->fetchColumn());   // borrowed for the callback
$db->put();      // give it back early
$db->discard();  // after a connection error
$db->stats();    // open, idle, waiting, max
```

- Build pools in `server.php` (each thread gets its own pool).
- A connection is dropped instead of returned when its request was
  canceled or passed its deadline, or a `with()` callback threw.
- An open PDO transaction is rolled back before reuse, then `reset` runs.
- Database connections per server = threads × `max`.

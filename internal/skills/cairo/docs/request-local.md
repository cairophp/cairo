# Request-local statics

A PHP thread runs many requests at once, one fiber each, and a static
property belongs to its class, so every request on the thread sees the same
value. Code that keeps request state in a static (the current tenant, user
or app instance) would read another request's value:

1. Request A sets `Tenant::$current = 'alice'` and waits on a query.
2. Request B runs on the same thread and sets `Tenant::$current = 'bob'`.
3. A resumes and reads `bob`.

Register such statics in `server.php`, and each request keeps its own value:

```php
use Cairo\RequestLocal;

RequestLocal::register(Tenant::class, 'current');   // before the server starts

$http->get('/orders', function () {
    Tenant::$current = $tenant;   // seen by this request and its async() tasks only
    // ...
});
```

- Each request starts with the value the property had when the server
  started. Objects are shared, as they would be anyway, and arrays are copied
  on write.
- What a request sets is seen by it and by its `async()` tasks, and dropped
  when the request ends.
- A fiber the app or a library makes itself (`new Fiber`) runs with the
  values of the request that resumed it, as a function that request called
  would.
- A static that `server.php` passed by reference before registering it
  (`sort(Tenant::$features)`) is still each request's own.
- Any visibility works, so a package's `protected static` can be registered.
  A subclass that inherits a static shares its parent's slot.
- Register in `server.php`, before the server starts. Every PHP thread runs
  it, so every thread registers its own.

**Illustration: A static that each request keeps for itself.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
use Cairo\RequestLocal;

RequestLocal::register(Tenant::class, 'current');

$http->get('/orders', function (Request $r) {
    Tenant::$current = $r->header('X-Tenant');
    $rows = loadOrders();            // waits
    return Response::json([Tenant::$current, $rows]);
});
```

1. Without `register()`, a static belongs to its class, so every request on the thread shares it. A sets its tenant, alice.
2. A waits on its query, and B runs on the same thread. B sets its tenant, bob.
3. B waits in turn. A resumes and reads bob: another request's value.
4. With `RequestLocal::register()` in server.php, each request has a slot of its own. A sets alice again.
5. A waits, and B sets bob in its own slot.
6. A resumes and reads alice. When fibers of two requests take turns, Cairo moves each registered value out and the next one in, which costs about 15 ns.

Statics nobody registered stay shared. A package that keeps request state in
one must have it registered, or it must run in [isolated mode](isolated-mode.md).

## How it works

When fibers of two different requests take turns on a thread, a fiber switch
observer in C moves each registered static's value out to the request that
stopped and moves the next request's value in. These are plain value moves:
no copies and no refcounting. A switch between fibers of the same request,
or any switch on a thread with nothing registered, costs one comparison.
With three statics registered, a fiber switch between requests took about
15 ns more (60 ns → 75 ns). Plain-text and PostgreSQL requests per second
were unchanged with nothing registered.

## The environment

`putenv()` is request-local the same way, in fiber and isolated mode: each
request starts from the environment `server.php` left (the process's, with
what `server.php` set with `putenv()` while the thread booted), its own
`putenv()` calls are seen by its `getenv()` only, and they are gone when it
ends. A library that calls `putenv()` once, behind a static of its own,
should do so while the app boots, not in its first request. `.env` loaders
such as phpdotenv run while the app boots, so their values reach every
request.

A job of [`offload()`](concurrency.md) runs on an offload thread, which runs
the jobs of every request one after the other. A `putenv()` in a job is that
job's: the next job starts again from the environment `server.php` left on
that thread.

The same holds for the rest of what a request begins with: a job begins
with the output buffers, the values of the registered statics and the
default locale (`Locale::setDefault()`) that the offload thread had once
`server.php` ran, and with no seed of `mt_srand()`. A buffer that a job left
open is dropped with what it holds. As on a request thread, an object in a
registered static is the same object for every job and an array is a copy,
and the time zone and the statics nobody registered are the thread's.

## The default locale

In fiber mode PHP's default locale (ext/intl: `Locale::setDefault()`, the
ini setting `intl.default_locale`) is request-local too, from Cairo 0.13.2:
each request starts with the locale the thread had when it began to serve
(php.ini's, or what `server.php` or the booting app set), a
`Locale::setDefault()` in a request is seen by that request alone, by its
PHP code and by PHP's own formatters (`NumberFormatter`,
`IntlDateFormatter`, `Collator` with no locale of their own), and it is gone
when the request ends. That is what a framework counts on which sets the
locale for every request, as Symfony's `Request::setLocale()` does: before,
a request that waited went on with the locale of whichever request had run
last on its thread. It costs a request nothing until two requests with
different locales take turns on a thread, and then about 0.1 µs a switch.

In isolated mode a thread has one request at a time, and the locale stays
as a request left it, like every other ini setting there. `setlocale()` is
the C library's and the whole process's, in every mode: do not call it in a
request.

## The last error of a call

What PHP keeps of the last error of a call is each request's own too, in
fiber and isolated mode, from Cairo 0.19: `error_get_last()`,
`json_last_error()`, `preg_last_error()`, libxml's errors
(`libxml_get_errors()`, and `libxml_get_last_error()` also where it reads
libxml2's own), `openssl_error_string()`, `intl_get_error_code()` and
`intl_get_error_message()`, `mysqli_connect_errno()` and
`mysqli_connect_error()`, `socket_last_error()` with no socket,
`posix_get_last_error()` and, from 0.20,
`DateTime::getLastErrors()`. A request starts with
none, and after a wait of any kind (a sleep, a query, an `await()`, a call
into Go, a [time slice](time-slices.md) that made it give way) it reads what
its own calls left, whatever the thread's other requests did meanwhile. The
fibers of one request share it, as the code of one request does under PHP.
An `offload()` job ([concurrency](concurrency.md)) begins with none either: the offload thread
runs the jobs of every request, and a job does not read what the job before
it left.

It needs no registration and costs nothing while the requests that take
turns on a thread hold no error. Between two requests that each hold one,
it is moved at the switch: about half a microsecond for each wait.

## Finding statics that hold request state

A package that hides request state in a static you did not register leaks
it silently: nothing crashes, and one user sees another's data. In
development, turn on the detector:

```php
Config::detectLeaks();
```

When a request ends, Cairo reads every static property of the app's classes,
a few levels into arrays and objects, and compares it with its value when the
previous request ended. It logs the ones that look like request state:

```
level=WARN msg="static changed by a request" route="GET /orders" static=App\Tenant::$current
```

- A value that was set and is then replaced again, such as the current
  tenant, is reported. So is a list that keeps growing.
- A value set once and kept (a lazy singleton or a setting), a cache that
  only gains keys, and a static that is cleared are not reported.
- Registered statics and Cairo's own are skipped. Skip others with
  `detectLeaks(ignore: ['Vendor\Thing::$cache'])`.
- Each static is logged at most once a minute.

It works in both modes: in isolated mode a static also carries over from one
request to the next. It reads every static on every request (about 3 ms on a
Laravel app), so keep it off in production. It only sees code that ran, so
exercise the app (its test suite, or a load test) with it on.
`examples/leaks` has a static that leaks, a growing list, a cache and a
registered static.

Where two requests really used one static at the same time, [`cairo run
--race`](races.md) names the lines of code that did.

## Worlds: several booted apps on one thread

A framework that was written for one app per process keeps the booted app's
state in statics: its container, its facades, whatever its packages
remember. No list of those statics is ever complete, and they are not one
request's: the app must find them again at its next request. To serve
requests side by side on one thread, boot one app for each request in
flight and give each app a world:

```php
use Cairo\World;

/** The thread's booted apps. A request in flight has one to itself. */
final class Apps
{
    /** @var list<array{World, Kernel}> */
    private array $idle = [];

    public function handle(Request $req): Response
    {
        [$world, $kernel] = array_pop($this->idle) ?? $this->boot();
        try {
            return $world->run(fn () => $kernel->handle($req));
        } finally {
            $this->idle[] = [$world, $kernel];
        }
    }

    /** @return array{World, Kernel} */
    private function boot(): array
    {
        $world = new World();
        return [$world, $world->run(fn () => bootTheFramework())];
    }
}
```

- Inside `run()` every static property of every class of the app and its
  packages holds that world's value. Nothing is registered and nothing is
  listed: a class that is loaded later, by any request, is included.
- A world starts with each static as its class declares it. A class that
  was loaded before the first `World` was made starts, in every world, with
  what it held then: what `server.php` set.
- A world keeps what its code sets from one `run()` to the next, as a
  worker process keeps its statics between requests. Nothing is dropped
  when a request ends; a framework resets what is one request's itself, as
  it does under any long-running server.
- An `async()` task runs in the world of the code that started it. A task
  can `run()` another world, for an app of its own, and the code that
  started it stays in its own. A fiber the app makes itself (`new Fiber`)
  runs in the world of the code that resumed it.
- Outside every world the statics hold the thread's own values: what they
  held when the first `World` was made, and what code outside every world
  has set since.
- Not part of a world: Cairo's own classes, and the statics of
  `RequestLocal::register()`, which stay one value per request inside a
  world too (register them before the first `World` is made). A static
  variable of a function (`static $x` in its body) and a global variable
  are not static properties: every world on the thread shares them.
- What code does to the thread is the thread's, not a world's: a file it
  included, a function, a class or a constant it declared, a stream wrapper
  it registered. Code that remembers in a static that it did so finds that
  static as declared in the next world, and does it again. On a thread with
  worlds three of these are then a success and nothing more, as long as the
  name stands for the same class as before: `stream_wrapper_register()`,
  `stream_filter_register()` and `class_alias()`. The others are not, and
  PHP has no place where Cairo could make them so: a constant declared again
  (`define()`, `const`) is a warning, `require` of a file that declares a
  function is a fatal error, and `require_once` of a file that returns data
  returns `true` the second time. Code that guards them by asking PHP
  (`defined()`, `function_exists()`, `require_once` for declarations) runs
  in any world; code that guards them with a static property does not. A
  runtime that boots one app for a thread and gives each request a world
  on it (below) boots nothing twice, and only what a request itself does
  this way is left to guard.
- An object that PHP's cycle collector frees later has its destructor run
  in whichever world runs then.
- It needs PHP 8.2, and works in every mode: where a thread runs one
  request at a time, `run()` enters and leaves the world the same way.

When the fibers of two worlds take turns, the values move as the registered
statics do above, for every static of the app at once. With 300 static
properties, about what a booted Laravel app has (280), entering a world and
leaving it again took 1.4 µs (two moves, about 2 ns a static each), and with
1,000 it took 6 to 8 µs. A world that does not run keeps only the values
that are not the declared ones, so a new world, which starts with the
declared values, costs what its code changes: with 3,000 statics of which
a request changes 30, making a world, running it and freeing it took 11 µs,
where it took 15 when a world kept every value. A thread whose next fiber
runs in the world it ran before moves nothing, and a server that makes no
`World` pays nothing: `sleep(0)` and `async()` cost the same as before on
it.
`examples/worlds` has a framework in miniature with its pool of booted apps.

### One booted app for all the requests of a thread

A booted app for each request in flight costs the app's memory for each of
them: 64 requests waiting on a database on one thread are 64 booted apps.
`World::keep()` has the worlds share ONE app. The thread boots its app once,
outside every world, and keeps the app's objects: from then on a world has
its own values for their declared properties as well as for the statics.

```php
use Cairo\World;

$kernel = bootTheFramework();            // once, outside every world
World::keep(objectsOf($kernel));         // every object the app leads to

/** The thread's worlds. A request in flight has one to itself. */
final class Worlds
{
    /** @var list<World> */
    private array $idle = [];

    public function handle(Kernel $kernel, Request $req): Response
    {
        $world = array_pop($this->idle) ?? new World();
        try {
            return $world->run(fn () => $kernel->handle($req));
        } finally {
            $this->idle[] = $world;
        }
    }
}
```

- A world starts with every kept object as it was when it was kept, and
  with every static as above. What a request sets in the app's objects (the
  user it signed in, the route it matched, the locale it chose) is in its
  world only, and the requests beside it find the app as it was booted, or
  as the last request of their world left it. A new `World` for each
  request starts each one from the booted app; a world that is used again
  is what a worker process is between its requests.
- Hand `keep()` every object that the app leads to, through properties,
  arrays and statics, as `reach()` in the example below collects them. An
  object that is left out is one object for all requests, with what the
  last of them set.
- What is no declared property stays one for the thread, in every world: a
  dynamic property, what PHP's own collections hold (`ArrayObject`,
  `SplObjectStorage`, a `WeakMap`), a static variable of a function, a
  global. Keep what must be the thread's there, or in an object that is not
  kept: a connection pool, a cache, the list of idle worlds itself.
- An object that a request makes is that request's, as ever. A kept object
  can point to it: the property that does is the world's.
- Objects of PHP's own classes, enum cases and lazy objects are left as
  they are. A class of the app that extends one of PHP's has its declared
  properties in the world and what PHP holds for it (the entries of an
  `ArrayObject`) shared.
- A kept object lives as long as its thread, and is not kept twice. Objects
  that the thread makes later, outside every world, can be kept then: the
  worlds that have run already start with what those hold.
- `keep()` is for the code outside every world, which booted the app:
  inside a world it throws an `Error`. It returns how many values a world
  has now, statics and properties together.

A switch between two worlds looks at every one of those values and moves
those that are not what the thread booted, the kept properties at the same
cost as the statics: entering a world and leaving it again took 1.1 µs
with 300 values, 3.5 µs with 1,000 and 10 µs with 3,000
(PHP 8.6, two moves each). A Laravel app with 46 packages has about 3,100.
`examples/worlds/shared.php` has an app in miniature that is booted once and
served in a world for each request in flight.

## Laravel

[cairophp/laravel](https://github.com/cairophp/laravel) serves a Laravel app
this way: a thread boots one app, keeps the objects it is made of
(`World::keep()`), and runs each request in a new world on it, so nothing of
Laravel or of a package is registered or reset. `php artisan cairo:serve`
starts it, and [cairophp/octane](https://github.com/cairophp/octane) uses it
for Octane's fiber mode (`php artisan octane:cairo --mode=fibers`). Run your
tests against either with `--leaks` (`--detect-leaks` under Octane) to see
what your app's requests still share. The guide:
[A Laravel app on Cairo](laravel.md).

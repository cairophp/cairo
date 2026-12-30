# Finding races

In [fiber mode](modes.md) the requests of a PHP thread share its static
properties and every service that is made once, and another request runs
whenever one waits. Code that reads such a property, waits and writes it
back can lose what the other request wrote, and code that keeps the current
user in one can answer with somebody else's. Neither shows with one request
at a time, so tests pass and the mistake comes with the load. The race
detector finds both:

```sh
cairo run --race server.php
```

It watches the static properties of the app's classes, and the properties of
each object that more than one task uses, while the app runs, and logs a
property that tasks race for, once, with the three lines of code that make
the race.

## A stale write

```php
$http->get('/buy', function (): Response {
    $left = Stock::$left;           // line 65
    sleep(0.05);                    // the payment: another request runs
    Stock::$left = $left - 1;       // line 67
    return Response::text((string) Stock::$left);
});
```

Two requests that come together both read 1000 and both write 999:

```
level=WARN msg="race (stale write)" property=Stock::$left read=/app/server.php:65 changed=/app/server.php:67 written=/app/server.php:67 hint="a task wrote what it had made of an old value, ..."
```

`read` is where the task read the property, `changed` where another task
changed it after that, and `written` where the first task wrote what it had
made of the old value. When the line is in a function, the line that called
it is there too. The ways out:

- Change it in one step with no wait in it: `Stock::$left--`, `.=`,
  `$list[$key] = $value`.
- Hold a [lock](concurrency.md#locks) from the read to the write, when the
  wait has to be in the middle.
- What is made once, such as a client that connects, is
  [`Sync\Once`](concurrency.md#locks)'s: two requests that both find it
  missing make it twice.

No wait has to be in the code: a [time slice](time-slices.md) can end
between the read and the write too.

A report is not a proof. The detector sees that a task read the property,
that another one changed it and that the first one then assigned to it. It
cannot see what the assigned value was made of, so a value that has nothing
to do with what was read is reported too. Look at the three lines first, and
[leave the property out](#turning-it-on) when the code is right.

## Another request's value

```php
$http->get('/hello/{name}', function (Request $r): Response {
    CurrentUser::$name = $r->param('name');     // line 73
    sleep(0.05);                                // a query
    return Response::text('hello ' . CurrentUser::$name);   // line 75
});
```

```
level=WARN msg="race (another request's value)" property=CurrentUser::$name set=/app/server.php:73 changed=/app/server.php:73 used=/app/server.php:75 hint="one request's value reached another: ..."
```

A request gave the property a value of its own, another request gave it
another, and the first one used that. Keep such a value in a variable, in
the request's [context](context-values.md), or in a static that is
[registered as request-local](request-local.md).

## In a shared service

An object that is made once and used by every request is the same as a
static, and it is the harder one to see, because the class looks like any
other:

```php
final class Greeter
{
    private string $name = '';

    public function greet(string $name): string
    {
        $this->name = $name;            // line 51
        sleep(0.05);                    // a query
        return 'hello ' . $this->name;  // line 53
    }
}

$greeter = new Greeter();               // one for all requests
$http->get('/greet/{name}', fn (Request $r): Response => Response::text($greeter->greet($r->param('name'))));
```

```
level=WARN msg="race (another request's value)" property=Greeter::$name set="/app/server.php:51 (called at /app/server.php:87)" changed="/app/server.php:51 (called at /app/server.php:87)" used="/app/server.php:53 (called at /app/server.php:87)" hint="one request's value reached another through an object they share: ..."
```

Pass the value as an argument, or make the object for each request. The
detector follows whatever object a second task uses: a service of a
container, a client that a static holds, an object that a request gives to
its [tasks](concurrency.md). An object that one request makes and uses alone
is not followed, and neither is a connection that a [pool](pools.md) hands
from one request to the next.

Which apps have shared services depends on what serves them:

| App | Its services |
|---|---|
| A server.php with its own container, Slim, Mezzio | Shared by the requests of a thread |
| Symfony with [cairophp/symfony-runtime](symfony.md) | Each request in flight has a kernel of its own, so only the tasks of one request share them. Statics are shared as anywhere |
| Laravel with [cairophp/laravel](https://github.com/cairophp/laravel) | Each request has its own values, statics included: nothing is watched, and the log says so |

## In a test run

Start the server with the detector, run the app's tests or a load test with
requests at the same time against it, and stop the server with `SIGINT` or
`SIGTERM`. It exits with status 66 when it found a race, so a CI job fails:

```sh
cairo run --race server.php & server=$!
vendor/bin/phpunit --testsuite api
kill -INT $server; wait $server
```

The detector reports what happened while it was on. A race that no two
requests made is not found, so give it requests that overlap.

## Turning it on

| Where | How |
|---|---|
| Command line | `cairo run --race server.php`, or `--race=false` for off |
| Environment | `CAIRO_RACE=on`; `0`, `false`, `no` and `off` are off |
| cairo.yml | `diagnostics.detect_races: true` |
| server.php | `Config::detectRaces()` |

The flag and the environment come before the other two. An app that asks for
it in server.php has the server start anew once, before it listens, because
the detector has to be there before PHP compiles any code.

A property that tasks race for on purpose is left out by its name:

```php
Config::detectRaces(ignore: ['App\Stats::$lastSeen']);
```

A class with no name is told by its place, as
`class@anonymous(/app/server.php:12)::$user`, and is left out by that.

## What it does not report

- A change in one step (`++`, `.=`, a key of an array), a cache that two
  requests fill with the same value, a value that is put back as it was.
- A task that sets a property and uses it before it waits, and does so again
  after the wait, such as a tenant or a locale that is set for each step.
  Each step uses its own value.
- What `RequestLocal` registered, and the statics of an app that runs in
  [worlds](request-local.md#worlds-several-booted-apps-on-one-thread), as
  Laravel does on [cairophp/laravel](https://github.com/cairophp/laravel):
  each request has its own there, and the log says so once.
- A readonly property, one with hooks, and the objects of PHP's own classes.

And what it cannot see:

- What was done with an object before a second task used it. The first two
  requests that share an object which one of them made can race unseen; the
  requests after them are watched.
- A list that every request adds to and then reads the end of
  (`$this->stack[] = $request`). Adding is one step, which is no race in
  itself.
- Two requests that write one key of a shared array
  (`Cart::$items['total'] = $total`). A key is changed in one step, and the
  detector follows the whole property, not each key of it.
- Globals, the static variables of a function, a property that no class
  declares, and a write through a reference (`$x = &Stock::$left`).
- The first use on a thread of a class whose declaration names constants
  that PHP has yet to evaluate.
- PHP threads against each other: each has statics of its own. What they
  share is [shared by a name](concurrency.md#shared-by-every-thread), and
  each step on it is one that nothing comes between.

In [isolated and classic mode](isolated-mode.md) a thread runs one request at
a time, so only the tasks of one request can race.

## What it costs

PHP's JIT is off while the detector is on, and it looks at every use of a
property. A Symfony page that only computes took about twice the CPU of the
same server without the detector. It is for development and tests, not for
production. A server that was started
without it runs none of it.

`examples/races` in the repository has each mistake, and the same routes done
right.

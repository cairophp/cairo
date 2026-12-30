# Which mode does my app need?

Cairo runs PHP in four ways, and the right one follows from your code, not
from taste. This page asks four questions and ends at a mode, with the one
line that turns it on and the guide that walks you through it.

## Four questions

**1. Is it a command, a queue worker or a script you run by hand?** Then it is
no server at all: `cairo run job.php` runs it once, from top to bottom. Its
waits still overlap when it uses `Cairo\go()`. Go to [Commands and
workers](workers.md).

**2. Is it a set of PHP files that the web server runs one by one**
(WordPress, Drupal 7, phpBB, a folder of scripts), or a front controller
that expects a fresh PHP for every request? Then it wants **classic mode**:
every request is a new PHP request, exactly as under PHP-FPM. Give
`cairo run` the folder, with no `server.php` at all:

```sh
cairo run public/
```

Go to [WordPress and other PHP scripts](wordpress.md).

**3. Does it keep the current request in globals, static properties or
singletons?** Laravel, Symfony and most frameworks do (a `Request` service,
a facade, a "current user" static). Then it wants
**isolated mode**: each PHP thread boots the app once and runs one request
at a time, with the superglobals filled and cleaned after each request.

```php
Config::concurrency('isolated');
```

Laravel gets this through Octane, with no `server.php` of your own:
[Laravel](laravel.md). Symfony's runtime takes another way: it gives each
request in flight a kernel of its own, so a Symfony app is served in fiber
mode, and in isolated mode when you ask for it: [Symfony](symfony.md).

**4. Is it new code, or code that keeps request state only in local
variables, the `Request` and the `Context`?** Then use the default,
**fiber mode**: one PHP thread runs many requests at once, and a request
that waits on a database or an API leaves the thread to the others.
Nothing to turn on. Start with [Your first app](first-app.md).

## The modes side by side

| | Fibers | Isolated | Classic | A script |
|---|---|---|---|---|
| Turn it on | the default | `Config::concurrency('isolated')` | `cairo run dir/`, or `Config::concurrency('classic')` | `cairo run file.php` |
| Requests on a thread at once | many | one | one | the script |
| The app boots | once per thread | once per thread | for every request | once |
| Globals and statics | shared by the requests of a thread | cleaned after each request | fresh for each request | the script's |
| `$_GET`, `$_POST`, `$_SERVER`, `echo`, `exit()` | yes, each request its own | yes | yes | as in the CLI |
| `session_start()` | yes, each request its own | yes, ended with each request | yes | yes |
| `go()`, `async()`, `offload()` | yes | yes | yes | yes |
| Fit for | APIs, gRPC, streams, many waits | frameworks | WordPress, script apps | commands, workers |

In **every** mode a request can do several things at once with `Cairo\go()`,
and a hooked wait (PDO on MySQL and PostgreSQL, curl, PHP streams, `sleep()`)
suspends only the fiber that waits. What changes is whether other *requests*
run on the thread meanwhile: in fiber mode they do.

## Is my code fiber-safe?

A thread in fiber mode runs your handlers side by side. Code is fiber-safe
when no request's data outlives it in a place another request reads. These
are not:

```php
final class Auth
{
    public static ?User $current = null;   // request B overwrites request A's user
}

$GLOBALS['tenant'] = $tenant;              // the same
```

These are:

```php
function show(Request $req, Context $ctx): Response
{
    $user = userOf($req);                  // a local variable
    Context::set('user', $user);           // for this request and the tasks it starts
    return Response::json(['id' => $user->id]);
}
```

Four tools help with code you cannot change:

- `Cairo\RequestLocal::register(Auth::class, 'current')` makes a static
  property each request's own ([Request-local statics](request-local.md)).
- `Config::detectLeaks()` logs every static property that a request changed,
  so you find the ones you missed. Use it while you test.
- [`cairo run --race`](races.md) logs the statics, and the properties
  of shared services, that two requests race for, with the lines that read,
  changed and wrote each. Use it while you test with requests at the same
  time.
- Running the same app in isolated mode is always possible: it is one line,
  and every request then has the thread to itself.

A static that holds what every request shares (a configuration, a compiled
route table, a cache of parsed templates) is fine: the problem is only data
of one request.

## Can I mix them?

The mode is the program's, and it holds for every server that the program
starts, HTTP and gRPC. A route can still do its own work in parallel in any
mode. To run a legacy part in isolated mode beside a new API in fiber mode,
run them as two programs on two ports behind your proxy.

## Next

- Details of each mode, with animations: [Concurrency in each mode](modes.md).
- [Isolated mode](isolated-mode.md), [Classic mode](classic.md),
  [Programs](programs.md).

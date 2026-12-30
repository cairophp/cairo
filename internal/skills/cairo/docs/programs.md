# Programs: `cairo run`

`cairo run` runs a PHP file as a program: once, from top to bottom, as `php`
does and as Go runs `main()`. A script ends when its last line has run. A
program that starts servers goes on until they stop. `cairo run` is new in
0.21 and does what `cairo serve` and `cairo php` do; an app written for them
runs on as it is ([Upgrading](upgrading.md)).

## A script

```php
<?php // report.php
use Cairo\Channel;
use Cairo\Sync\WaitGroup;
use function Cairo\go;

$found = new Channel(3);
$wg = new WaitGroup();
foreach (['orders', 'invoices', 'refunds'] as $name) {
    $wg->go(function () use ($name, $found): void {
        sleep(1);                       // a query, a download
        $found->send("$name is ready");
    });
}
$wg->wait();
$found->close();
foreach ($found as $line) {
    echo $line, "\n";
}
```

```sh
cairo run report.php
```

It takes one second and not three: the file and each `go()` have a fiber of
their own, and what waits suspends only its fiber
([Concurrency API](concurrency.md)).

A script has what `php` gives it: `$argv`, `STDIN`, its exit status,
`session_start()`, `set_time_limit()` ([PHP command line](cli.md)). `PHP_SAPI`
is `cli`; where a program's server answers a request it is `cairo`, so code
that asks whether it runs in a terminal gets the right answer in both.
Errors are written to standard error, so what the script prints stays clean.
The options of `cairo run` stand before the file, and all that follows the
file is the script's own:

```sh
cairo run -d memory_limit=512M import.php --from 2026-01-01
```

What a script waits for suspends only the task that waits: a database, a
download, a command, and also standard input or a terminal
(`fgets(STDIN)`, `file_get_contents('php://stdin')`), a named pipe whose
other side is not there yet, and a child process (`pcntl_wait()`,
`pcntl_waitpid()`). The [list](nonblocking.md#what-needs-no-line-in-your-app)
has them all.

A task that computes and never waits does not hold the others up: it gives way
to them every 5 ms ([time slices](time-slices.md)).

PHP's opcache and its JIT are on, as in a server, so a script that computes
runs faster than with `cairo php`: a sieve took half the time. A very short
one starts about 15 ms later for it, which `-d opcache.enable=0` saves.

## A server

```php
<?php // server.php
use Cairo\Http;
use Cairo\Http\{Request, Response};
use function Cairo\go;

echo "starting\n";                              // printed once

$shop = 'Cairo shop';

$api = new Http\Server(':8080');
$api->get('/', fn () => Response::text($shop));
$api->get('/orders/{id}', fn (Request $r) => Response::json(['id' => (int) $r->param('id')]));

$admin = new Http\Server('127.0.0.1:8081');
$admin->get('/health', fn () => Response::text('ok'));

go(fn () => $admin->serve());
$api->serve();                                  // waits here until the server stops

echo "stopped\n";                               // printed once, on the way out
```

```sh
cairo run server.php
```

- **Each server is an object of its own**, `Cairo\Http\Server` or
  `Cairo\Grpc\Server`, and a program can have several. Its settings are its
  methods ([HTTP server](http-server.md), [gRPC](grpc.md)).
- **`serve()` waits until its server has stopped**, so a second server is
  served from a task, with `go()`.
- **Everything else is ordinary code.** A task beside the servers is a
  `go()` before `serve()`. There is one of it, however many PHP threads
  answer requests.

A gRPC server is the same, with the classes that [`cairo
gen`](command-line.md#cairo-gen) wrote:

```php
$grpc = new Cairo\Grpc\Server(':9000');
$grpc->service(Stock::class);
go(fn () => $grpc->serve());
```

`examples/run` has two HTTP servers, a gRPC server, a background task and a
script.

Make every server, with its routes and services, before the first `serve()`.
A server or a route that comes later is an error that says so.

## What handlers share with the program

Requests are answered by PHP threads, one per CPU by default (`--threads`,
or `threads:` in cairo.yml), and PHP threads share no memory. So at the first
`serve()` each thread gets **a copy** of the handlers and of the variables
they use. The threads load the program's code and do not run the file.

The rule is short: **a name makes a thing shared, and a variable is copied.**

```php
use Cairo\Sync\Atomic;

$title = 'My shop';                  // each thread has its own copy
$hits = Atomic::named('hits', 0);    // one, for the program and all threads

$api->get('/', fn () => Response::text($title . ' ' . $hits->add(1)));
```

| To share | Use |
|---|---|
| A counter or a flag | `Atomic::named()` |
| Data by its key | `Map::named()` |
| Jobs and messages | `Channel::named()` |
| A lock | `Mutex::named()` |

[Shared by every thread](concurrency.md#shared-by-every-thread) has each of
them. What follows from the rule:

- A handler that changes a variable changes the copy of its own thread, and
  the program does not see it.
- What the program changes after `serve()` has begun, the handlers do not
  see.
- Constants, static properties, `ini_set()`, the time zone and the
  environment that the program set before `serve()` are copied as well. So
  are the settings that it made with functions of PHP's extensions
  (`mb_internal_encoding()`, `libxml_use_internal_errors()`,
  `libxml_set_external_entity_loader()`, `stream_context_set_default()`,
  `mysqli_report()`), its stream wrappers and its stream filters.
  Composer's `autoload.php` runs on each thread.
- A `static` variable inside a closure starts at its declared value on each
  thread.
- PHP's session is the program's own, and each request has another. A
  handler that calls `session_start()` has the save handler and the session
  settings that the program set before `serve()`
  ([Sessions in fiber mode](modes.md#sessions-in-fiber-mode)). With
  `session.auto_start` the handlers' requests begin their sessions by
  themselves, and the program itself begins none.

Some things cannot be copied. A handler that uses one stops the program at
`serve()`, with an error that names the handler, the variable and the way
out:

| A handler uses | Instead |
|---|---|
| A database connection of the program | A [`Cairo\Pool`](pools.md): each thread opens its own |
| An open file or a socket | Open it in the handler, or let one task own it and send to it on a `Channel::named()` |
| A variable by reference, `use (&$count)` | `Atomic::named()` or `Map::named()` |
| A `Channel` or a lock with no name | The same with a name |
| An object of a class with no name (`new class`), or a closure made in one | Give the class a name |

A handler can be written anywhere in your code: several on one line, or one
inside another.

### Offloaded jobs

`offload()` sends a job to the offload threads, which start with the
servers. Before that, and in a script that starts no server, the job runs in
place, on the program's own thread. The program's other tasks go on beside
it, one at a time. The result is a copy and a failure is an
`OffloadException` in both cases, so the same code works.

### One thread

With `--threads 1` (or `threads: 1`) the requests run on the program's own
thread, each in its fiber. Then nothing is copied: the program and all
handlers use the same variables, as in Node, and `use (&$count)` works. PHP
then uses one CPU. `exit()` in a handler ends its request, not the program,
and a fatal error in a handler ends both.

## How a program ends

| What happens | What Cairo does |
|---|---|
| `SIGTERM` or `SIGINT` | The servers stop taking connections and answer the requests in flight (`--grace`, 30 s). Then `serve()` returns and the code after it runs |
| The file's last line has run, or `exit()` | The same, and the process ends with the script's exit status. Tasks that still run end with it, as goroutines do |
| An exception that nobody catches, in the file or in a task | It is logged, the requests in flight are answered, and the process ends with status 255, so that a supervisor such as systemd or Docker starts it again |

A program that waits for something else than a server, such as a channel that
its handlers send to, has that wait ended once its servers have stopped.

### Stop it yourself

Most programs need no code for this. A program that wants to stop in an order
of its own takes the signal on a channel and shuts its servers down, as in Go:

```php
use Cairo\Channel;
use Cairo\Signal;

$stop = new Channel(1);
Signal::notify($stop, Signal::TERM, Signal::INT);

go(fn () => $api->serve());
go(fn () => $grpc->serve());

$stop->recv();         // waits here
$api->shutdown();      // no new connections; returns once the last request is answered
$grpc->shutdown();
echo "bye\n";
```

- `shutdown()` gives the requests in flight as long as `--grace` allows, and
  then the server's `serve()` returns too. The other servers go on. Under
  `$ctx->withTimeout()` only the wait ends sooner, not the stop.
- A signal that the program takes is its own: Cairo does nothing more for it,
  so a program that takes `SIGTERM` must end by itself. `--drain` is part of
  Cairo's own stop and does not apply then.
- Nothing waits for the channel. Give it a buffer: a signal that finds it full
  is lost.
- When the file's own `serve()` returns, the program goes on to its last line
  and ends. So let the file wait for the channel, as above, and serve in tasks.

The signals are `HUP`, `INT`, `QUIT`, `USR1`, `USR2`, `TERM` and `WINCH`.
`notify()`, `serve()` and `shutdown()` are for the program and its tasks. A
handler that wants the program to stop sends on a channel with a name:

```php
$quit = Channel::named('quit', 1);
$api->post('/admin/stop', function () use ($quit) {
    $quit->trySend(true);
    return Response::text('stopping');
});

go(fn () => $api->serve());
$quit->recv();
$api->shutdown();
```

PHP's `pcntl_signal()` works too, in the file and not in a request's handler.
It gives a signal back to Cairo with `SIG_DFL`.

A handler that fails is the request's matter alone, as in any server: a 500,
and the program goes on.

## New code

The file runs once, so new code needs a new start. `--watch`, `SIGUSR1` and
`cairo admin reload` [restart the program in place](reload.md): the requests
in flight are answered first, and the process keeps its number. Until the
program listens again, a new connection is refused, so in production restart
one instance at a time behind a proxy.

Under `--watch`, a program that ended by itself waits for your next change
and then runs again: save a file with a syntax error, read the error, fix it
and save. `SIGUSR1` does not wait: new code that fails at the start ends the
process with status 255. `cairo run -l server.php` finds a syntax error in
that file before you send it.

## Settings

What belongs to one server is set on its object: `$api->tls(...)`,
`$api->compress()`. What belongs to the process is set with `Cairo\Config`:

```php
use Cairo\Config;
use Cairo\Http\Server;

Config::threads(8);              // PHP threads that answer requests; default: one for each CPU
Config::maxMemory('256M');       // a thread past it is replaced
Config::slowRequests(1.0);       // log requests that take longer, in seconds

$api = new Server(':8080');
$api->compress();
$api->serve();
```

Call them before the first `serve()`: the PHP threads start with what is set
by then. A later call, or one in a request, is a `LogicException`.

| Set with `Config::` | What it is |
|---|---|
| `threads()`, `offloadThreads()` | The PHP threads. With `threads(1)` everything runs on [one thread](#one-thread) |
| `concurrency()` | `'fibers'` (the default), `'isolated'` or `'classic'`: [how a thread runs requests](modes.md) |
| `maxInFlight()`, `maxRunning()`, `maxQueueWait()`, `newestFirstAfter()` | More requests than the server can run: [Overload](overload.md) |
| `maxRequests()`, `maxMemory()` | When a thread is [replaced by a new one](supervision.md) |
| `maxTotalMemory()` | From how much memory on [requests wait](overload.md#when-memory-is-almost-full) |
| `timeSlice()` | How long one task may compute before the others go on: [Time slices](time-slices.md) |
| `sharedLimits()` | The memory of [what threads share by a name](concurrency.md#shared-by-every-thread) |
| `slowRequests()`, `heavyRoutes()`, `tracing()` | What is [logged and traced](observability.md) |
| `detectBlocking()`, `detectLeaks()`, `detectRaces()` | Finding [blocking code](blocking.md), leaks and [races](races.md) while you develop |
| `hooks()`, `nonBlocking()`, `blocking()` | Which PHP functions [suspend only their task](runtime-hooks.md) |
| `resetAfterRequest()` | What is reset after each request in [isolated mode](isolated-mode.md) |

- **The program's own tasks** have `timeSlice()`, `hooks()`, `nonBlocking()`,
  `blocking()` and `detectRaces()` from the call on, in a script too. The
  others are about the servers' requests.
- **With one thread** nothing is replaced: `maxRequests()` and `maxMemory()`
  do nothing.
- **`detectRaces()`** starts the program again, with the detector, at the
  call. What the file did before it is done twice, so make it the first line,
  or use `cairo run --race`, which needs no code.

**In cairo.yml.** [cairo.yml](configuration.md) sets most of them without
code. A setting has one place: one that is in both is an error that names the
two. An option of `cairo run` (`--threads`, `--offload-threads`,
`--time-slice`, `--race`) wins over either ([Command
line](command-line.md#cairo-run)). [`--mode`](#choosing-the-mode) wins over
cairo.yml alone.

A server in cairo.yml gives its settings to the server that the program makes
on the same address. With no address, `new Http\Server()` is the first
`http:` server of cairo.yml and `new Grpc\Server()` the first `grpc:` one, so
the address is written once, and `cairo run --listen :9090 server.php` changes
the HTTP one for that run.

**Handlers for Go and Rust.** `Cairo\handle()` declares a function that the
app's [Go or Rust code](native-functions.md) calls by its name:

```php
use function Cairo\handle;

handle('orders.paid', fn (array $order, Context $ctx) => $orders->markPaid($order['id']));
```

`examples/run/settings.php` in the Cairo repository is a server with settings
of both kinds.

## Choosing the mode

A program's servers run many requests at once on each PHP thread: fiber mode.
`--mode` chooses another way for one run:

```sh
cairo run server.php                  # fiber mode: many requests on a thread at once
cairo run --mode isolated server.php  # one request on a thread at a time, the app stays in memory
cairo run --mode classic server.php   # each request in a fresh PHP, as under PHP-FPM
```

| `--mode` | The app between two requests | Made for |
|---|---|---|
| `fiber` (the default) | stays in memory | new code, and apps that keep nothing of a request in globals or statics |
| `isolated` | stays in memory | apps that keep the current request in a global, a static or a singleton |
| `classic` | is loaded again for each request | sets of scripts, and code that was written for PHP-FPM |

[Concurrency in each mode](modes.md) compares them.

- **A file that makes no servers** is a script, and runs once. With `--mode
  classic` it is served instead, on `--listen` (`:8080`): `cairo run --mode
  classic public/index.php` runs it for each request, with its folder as the
  document root, as [a folder is served](classic.md#serving-a-folder).
- **A folder** is always served in classic mode, with the option or without.
  Another mode is an error: its scripts would declare their functions a second
  time.
- **`app.mode` in cairo.yml** is the same setting, and the option wins over it.
- **Code that sets a mode** with `Config::concurrency()` keeps the last word:
  an option that names another one is an error that shows both places. Code
  that needs its mode is so never run in a wrong one. Leave the call out of
  code that should run in any.

## What else `cairo run` takes

```sh
cairo run public/              # a folder: a site, as under nginx and PHP-FPM
cairo run -r 'echo 1;'         # PHP's -r, -l, -i, -m, -v and --ri
echo '<?php echo 1;' | cairo run -
```

- **A file is a program and a folder is a site** ([Serving a
  folder](classic.md#serving-a-folder)). `cairo run public/index.php` runs
  that page once and prints it. To serve the site, name the folder. The
  options stand before either; one that comes after a folder is an error.
- **Symfony's front controller** with
  [cairophp/symfony-runtime](frameworks.md#symfony-through-its-front-controller)
  starts a server itself: `cairo run public/index.php`.
- **A `server.php` that returns a `Cairo\App`** is served as before.

[Command line](command-line.md#cairo-run) has every option.

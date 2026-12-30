# Programs: `cairo run`

`cairo run file.php` runs a PHP file once, from top to bottom, in a fiber
of its own: a script, or a program that starts servers itself, as Go's `main()`
does. Cairo 0.20 and older have no `cairo run`, and neither has an older
cairo CLI (`cairo upgrade --cli`).

## A server

```php
<?php // server.php
use Cairo\Http;
use Cairo\Http\{Request, Response};
use Cairo\Sync\Atomic;
use function Cairo\go;

$hits = Atomic::named('hits', 0);               // shared by every thread

$api = new Http\Server(':8080');
$api->get('/', fn () => Response::text('hit ' . $hits->add(1)));

$admin = new Http\Server('127.0.0.1:8081');
$admin->get('/health', fn () => Response::text('ok'));

$grpc = new Cairo\Grpc\Server(':9000');
$grpc->service(Orders::class);                  // the class `cairo gen` code names

go(fn () => $admin->serve());                   // each serve() waits: tasks for the others
go(fn () => $grpc->serve());
$api->serve();                                  // returns once its server has stopped

echo "stopped\n";                               // runs once, on the way out
```

## The rules

1. **The file runs once**, on a thread of its own. A task before `serve()`
   (a consumer, a timer) is one task, however many PHP threads there are.
2. **Make every server, route and service before the first `serve()`.** One
   that comes later is a `LogicException`.
3. **A name makes a thing shared, a variable is copied.** At the first
   `serve()` each PHP thread gets a copy of the handlers and of the
   variables they use. A handler's change to one is seen by its own thread
   alone; what the program changes later, no handler sees. Share with
   `Atomic::named()`, `Map::named()`, `Channel::named()`, `Mutex::named()`.
4. **What cannot be copied stops the start**, with an error that names the
   handler, the variable and the way out: an open PDO (use `Cairo\Pool`), an
   open file or socket (one task owns it and reads a `Channel::named()`),
   `use (&$x)` (`Atomic::named()`), a `Channel` or lock with no name, an
   object of an anonymous class, a closure made in one.
5. **The files are read again by each thread**, without running them: one
   that changed since the program started has it start anew.
6. `--threads 1` runs the requests on the program's own thread: every
   variable is shared, on one CPU.

## A script

`cairo run job.php --its --options`: `$argv`, `STDIN` and the exit status are
as under `php`, `PHP_SAPI` is `cli`, and `go()`, `WaitGroup`, channels and
`offload()` work. `offload()` runs its job in place in a script, and in a
program until its servers have started: there are no offload threads before.
A task that computes gives way to the others every 5 ms.
Options of `cairo run` (`-d`, `--threads`) stand **before** the file. Errors
are written to standard error.

`session_start()` works in the program's own code and in a request's handler,
in every mode. `set_time_limit()` works in the program's own code; in a
request's handler it needs `Config::concurrency('classic')`.

## How it ends

- SIGTERM or SIGINT: the servers answer what is in flight (`--grace`),
  `serve()` returns, the code after it runs. A wait on a channel that only
  handlers send to is ended then. This needs no code.
- To stop in an order of its own, the program takes the signal and shuts
  its servers down (below). `pcntl_signal()` works too, in the file and not
  in a request's handler.
- The last line or `exit()`: the same, with the script's status; tasks that
  still run end with it.
- An uncaught exception in the file or in a task: logged, the requests in
  flight are answered, status 255. Let a supervisor start it again; catch in
  the task what should not end the program.

```php
use Cairo\{Channel, Signal};

$stop = new Channel(1);
Signal::notify($stop, Signal::TERM, Signal::INT);   // Cairo does nothing for these now

go(fn () => $api->serve());
go(fn () => $grpc->serve());

$stop->recv();
$api->shutdown();      // answers what is in flight (--grace), then returns
$jobs->close();        // the worker ends, after the last request
$workers->wait();      // a WaitGroup
$grpc->shutdown();
```

Give the channel a buffer: a signal that finds it full is lost. When the file's
own `serve()` returns the program goes on to its last line and ends, so a
`shutdown()` in a task needs the file to wait for that task. A handler that
wants the program to stop sends on a `Channel::named()`; `notify()`, `serve()`
and `shutdown()` are errors there.

New code needs a new start: `--watch`, SIGUSR1 and `cairo admin reload`
restart the program in place.

## Which command

| You have | Run |
|---|---|
| A script, or a file with `new Http\Server(...)` | `cairo run file.php` |
| A site as a folder (WordPress, a set of scripts) | `cairo run public/` |
| Symfony's `public/index.php` | `cairo run public/index.php` with cairophp/symfony-runtime 0.3.2 or later (an older one needs `cairo serve public/index.php`: `cairo run` would print one page) |
| `cairo.yml` with an `app.entry`, or `server.php` here | `cairo run` |

`cairo serve` and `cairo php` are the older commands. They work as before,
and `cairo serve` runs a file that makes its own servers as a program too (it
is what the images start); write `cairo run`.

## Settings

A server's settings are methods of its object (`$api->tls()`,
`compress()`). The process's are `Cairo\Config`, before the first `serve()`:

```php
use Cairo\Config;

Config::threads(8);              // default: one for each CPU
Config::concurrency('isolated'); // default 'fibers'; 'classic' as PHP-FPM
Config::maxMemory('256M');
Config::slowRequests(1.0);
```

The others: `offloadThreads()`, `maxInFlight()`, `maxRunning()`,
`maxQueueWait()`, `newestFirstAfter()`, `maxRequests()`, `maxTotalMemory()`, `timeSlice()`,
`sharedLimits()`, `heavyRoutes()`, `detectBlocking()`, `detectLeaks()`,
`detectRaces()`, `tracing()`, `resetAfterRequest()`, `hooks()`,
`nonBlocking()`, `blocking()`. A call after the servers have started, or in a request, is
a `LogicException`. `cairo.yml` sets most of them without code; one that is in
both is an error that names both places, and an option of `cairo run`
(`--threads`, `--time-slice`, `--race`) wins over either. With one thread
nothing is recycled (`maxRequests()`, `maxMemory()`).

`Cairo\handle('orders.paid', fn (array $args, Context $ctx) => ...)` declares
a handler that Go or Rust code in the binary calls.

A server in `cairo.yml` gives its settings to the program's server on the same
address. `new Http\Server()` with no address is the first `http:` server of
`cairo.yml` (`Grpc\Server()` the first `grpc:` one), so the address is written
once and `--listen` changes it.

## A file that returns a `Cairo\App`

The older way to declare servers. It works until 1.0, and `cairo run` and
`cairo serve` both serve it:

```php
$app = new Cairo\App();
$app->threads(8);                       // Config::threads(8)
$app->http(':8080')->get('/', $home);   // $api = new Http\Server(':8080'); $api->get('/', $home);
return $app;                            // $api->serve();
```

- **Every PHP thread runs the whole file**, so nothing in it may happen once
  only, and a variable is each thread's from the start.
- `$app->http()` and `$app->grpc()` return the same servers as `new
  Http\Server()` and `new Grpc\Server()`, `$app->handle()` is
  `Cairo\handle()`, and every other method is one of `Cairo\Config` with the
  same name.
- To move one to a program: make the servers with `new`, the settings with
  `Config::`, replace `return $app` by the `serve()` calls (all but the last
  in `go()`), then start it with `cairo run --threads 2`: what a handler
  cannot take along is named by the error at the start. `PHP_SAPI` is then
  `cli` in the handlers too.

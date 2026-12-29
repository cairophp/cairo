# Programs: `cairo run`

`cairo run file.php` runs a PHP file once, from top to bottom, in a fiber
of its own: a script, or a program that starts servers itself, as Go's `main()`
does. No `Cairo\App`, no `return`. It is in the runtime (the image, or a
standalone binary) after 0.20; check with `cairo help`. The cairo CLI may
not hand it on yet.

## A server

```php
<?php // server.php
use Cairo\Http;
use Cairo\Http\{Request, Response};
use Cairo\Sync\Atomic;
use function Cairo\go;

$hits = Atomic::named('hits', 0);               // shared by every thread

$api = new Http\Server(':8080');                // the methods of $app->http()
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
   object of an anonymous class.
5. **One handler closure on a line**: two look-alikes on one line cannot be
   told apart.
6. `--threads 1` runs the requests on the program's own thread: every
   variable is shared, on one CPU.

## A script

`cairo run job.php --its --options`: `$argv`, `STDIN` and the exit status are
as under `php`, `PHP_SAPI` is `cli`, and `go()`, `WaitGroup`, channels and
`offload()` work. A task that computes gives way to the others every 5 ms.
Options of `cairo run` (`-d`, `--threads`) stand **before** the file. Errors
are written to standard error.

`session_start()` and `set_time_limit()` work in the program's own code. In
a request's handler they need `app: mode: isolated` (sessions) or `classic`
(both) in `cairo.yml`, as with `Cairo\App`.

## How it ends

- SIGTERM or SIGINT: the servers answer what is in flight (`--grace`),
  `serve()` returns, the code after it runs. A wait on a channel that only
  handlers send to is ended then. A program that wants a signal for itself
  handles it with `pcntl_signal()` in the file, not in a request's handler:
  Cairo then does nothing for that signal, until `SIG_DFL` gives it back.
- The last line or `exit()`: the same, with the script's status; tasks that
  still run end with it.
- An uncaught exception in the file or in a task: logged, the requests in
  flight are answered, status 255. Let a supervisor start it again; catch in
  the task what should not end the program.

New code needs a new start: `--watch`, SIGUSR1 and `cairo admin reload`
restart the program in place.

## Which command

| You have | Run |
|---|---|
| A script, or a file with `new Http\Server(...)` | `cairo run file.php` |
| A file that returns a `Cairo\App` | `cairo serve server.php` (`cairo run` serves it too) |
| A site as a folder | `cairo serve public/` or `cairo run public/` |
| Symfony's `public/index.php` | `cairo serve public/index.php`; `cairo run` would print one page |

Settings of the process are in `cairo.yml` or options of `cairo run`; a
server in `cairo.yml` gives its settings to the program's server on the same
address.

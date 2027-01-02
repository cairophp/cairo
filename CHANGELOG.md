# Changelog

All notable changes to Cairo. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/). Before 1.0, a minor version may
change the PHP API; patch versions do not.

## [Unreleased]

### Changed

- A server with several PHP threads answers light pages more often: their
  answers no longer all pass through one queue and one goroutine on their way
  to the clients. With 2 PHP threads on 2 CPUs, a page that only prints is
  answered about 6% more often, and one that reads a row from MySQL about 4%.
  A framework's pages are answered about as often as before.
- The headers of an answer cost the server less: they are copied once on their
  way from PHP to the client, not three times. A page that only prints is
  answered about 2% more often; a framework's page costs the same.

## [0.21.2] - 2027-01-01

A server on PHP 8.5 or 8.6, or on a `-trixie` image, could crash because of a
fault in PHP's JIT. It is repaired: upgrade soon. And a request in fiber mode
costs again what it cost in 0.20.0, or less. No change to the PHP API: an app
on the image tag `0.21` and the stubs `^0.21` has nothing to change.

### Fixed

- A server could crash, or change memory that belongs to other code, where
  often-run code calls a static method on an object (`$this->method()`,
  `$object->method()`). PHP's JIT compiled the end of such a call wrongly: a
  call that began a new page of PHP's stack did not give it back, and the
  calls after it wrote past the end of the page before. PHP has this fault
  itself (seen in 8.3 to 8.6), with and without Cairo, but a request in a fiber
  has small pages and meets their end more often. Every Cairo release with
  PHP's JIT has it: the binaries of PHP 8.5 and 8.6, and the `-trixie` images
  of each PHP. Until you upgrade, `opcache.jit=off` avoids it. Cairo's
  builds of PHP now repair it, and so does the PHP of the `-trixie` images. A
  PHP that you built yourself needs `scripts/patch-php.sh` on its source.

### Changed

- In fiber mode, a request's `$_GET`, `$_POST`, `$_COOKIE`, `$_SERVER`,
  `$_FILES` and `$_REQUEST` are built where its code first uses one of them.
  From 0.21.0 on every request paid for them, also one whose handler reads
  only the `Request`. Nothing changes in what they hold. A warning about the
  request's input (more than `max_input_vars` variables) goes to the log, as
  under PHP-FPM, and only for a request that uses them.
- A request in fiber mode costs again what it cost in 0.20.0, or less: its
  headers are unpacked where its code asks for one, its memory limit and the
  page it may write with `echo` are set up in fewer steps, and a PDO call on
  MySQL or PostgreSQL no longer looks for SQLite's settings each time.

## [0.21.1] - 2026-12-31

One fix for fiber mode: an app whose requests nest many error handlers and
wait inside them could have another request's error in its handlers. No
change to the PHP API: an app on the image tag `0.21` and the stubs `^0.21`
has nothing to change.

### Fixed

- In fiber mode, the error handlers of a request are its own however many it
  has set, also where it waits. Up to now that held for the first eight.

## [0.21.0] - 2026-12-30

A PHP file is a program. `cairo run server.php` runs it once, from top to
bottom, and it makes its servers itself, as in Go: `new Http\Server(':8080')`,
`new Grpc\Server(':9000')`, several in one file, each with a `serve()` that
blocks. The same command runs a script with its arguments and serves a folder,
and `--mode classic` or `--mode isolated` says how requests are served.
`Cairo\App`, `cairo serve` and `cairo php` work as before. Tasks are started
with `go()`, with locks, groups, `defer()` and a race detector, and a name
makes a channel, a map or a lock the same for every PHP thread. In fiber mode
`$_GET`, `echo`, `exit()` and sessions are each request's own, and so is
`memory_limit`.

**Upgrade a server in fiber mode soon**: a request that waited while PHP
serialized or sorted its objects could crash the server, and what `strtok()`,
`readdir()` and a few other functions keep for their next call could reach
another request (the first entries under Fixed). The Mercure hub is
gone. [Upgrading](https://github.com/cairophp/docs/blob/main/upgrading.md) has
what to look at.

### Added

- **`$_GET`, `echo`, `header()` and `exit()` work in fiber mode.** A handler
  can read its request and answer it the way PHP always has:
  `$_GET`, `$_POST`, `$_FILES`, `$_COOKIE`, `$_REQUEST`, `$_SERVER`,
  `php://input` and `filter_input()` to read, `echo`, `header()`,
  `setcookie()`, `http_response_code()`, `flush()` and
  `fastcgi_finish_request()` to answer. Many requests run at once on a PHP
  thread, and each has its own of all of these, also after a wait. A handler
  that returns nothing answers with what it echoed; one that returns an
  answer sends that, with the headers it set beside it. An answer is sent
  whole up to 1 MiB, and is a stream from there or from `flush()` on.
  Before, the superglobals were empty in fiber mode, `echo` went to the
  server's output and the client got `null`. Global variables of your own
  and shutdown functions are still the thread's.
  `examples/plain-php` has each of them.
- **`header_register_callback()` works in every mode.** In fiber and isolated
  mode the callback was never called.
- **`memory_limit` is each request's own in fiber mode.** Many requests run
  at once on a PHP thread, and each may have `memory_limit` for itself, as
  under PHP-FPM. One that passes it ends alone: its client gets a 500 (gRPC
  `INTERNAL`), the log has the error with its file and line, its objects run
  their destructors, so a pool has its connection back, and the thread goes
  on with the others. `ini_set('memory_limit')` in a request is that
  request's own. Before, the limit was the thread's: a heavy page ended the
  thread with every request on it, and pages that were all within the limit
  failed because they waited at the same time (200 requests of 14 MB at once
  on 4 threads: 200 times a 500 before, 200 answers now). What code keeps in
  static properties counts for the thread, which is replaced between two
  requests once that alone has come to `memory_limit`. A single allocation
  past PHP's hard limit (twice `memory_limit`) still ends the thread. Needs
  PHP 8.6, or a release of PHP 8.3 to 8.5 with the hard limit.
- **Requests wait when the server's memory is almost full** (fiber mode).
  Once the PHP threads together have three quarters of the memory that the
  container (or the machine) allows, a thread that has requests under way
  takes the next one when one of them has ended, instead of filling the
  memory until the system ends the server. `limits.max_total_memory` in
  `cairo.yml` and `Config::maxTotalMemory()` name another limit, 0 for none,
  and the log says when requests wait. Those 200 requests: 1,197 MB at the
  highest with no limit, 368 MB with one of 200 MB, and all answered.
- **`session_start()` works in fiber mode.** Many requests run at once on a
  PHP thread, and each has PHP's session of its own: `$_SESSION`, the
  cookie, `session_name()` and the other settings, with every save handler
  (files, Redis, Memcached, one of the app's). Two requests of one visitor
  run one after the other, as under PHP-FPM, and the one that waits for the
  session holds no thread. The session is written before the answer goes. A
  save handler and session settings that are set before `serve()` are for
  every request, and what a handler sets is for its own. One task of a
  request may use the session at a time: a second one's call throws a
  `RuntimeException`. Before, `session_start()` threw an `Error` in fiber
  mode. The Memcached save handler's own waits still hold the thread.
- **`go()`, `Sync\WaitGroup` and `Sync\Group`: tasks as Go has goroutines.**
  `Cairo\go($fn, ...$args)` starts a task of the request and returns
  nothing. What the task found goes on a `Channel`, and code waits for
  tasks with a `Cairo\Sync\WaitGroup` (`go()`, `add()`, `done()`,
  `wait()`; a count below zero is a failure of the task that counted) or a
  `Cairo\Sync\Group`, whose tasks succeed or fail together:
  the first exception cancels the others and leaves `wait()`, and
  `limit($n)` bounds how many run at a time. An error that the code
  expects is caught in the task and sent on the channel. An exception that
  leaves a task is written to the log and ends its request: the wait the
  request is in, and every later one, throws `Cairo\Context\TaskFailed`,
  whose `getPrevious()` is the exception. A handler can catch it and still
  answer, and uncaught it is a 500. A task that was canceled has not
  failed. Under `withoutCancel()` the context that ends is that one and
  not the request's, and the failure of a task whose request was already
  answered is only logged. A call into Go that is under way when a task
  fails runs to its end first. `async()`,
  `await()` and `all()` work as before. `examples/tasks` has each.

- **A request whose tasks all wait for one another ends with an error that
  says so.** Go ends a program with "all goroutines are asleep" when
  nothing can go on; a request that did the same (a `WaitGroup` with one
  `add()` too many, two locks taken in opposite orders, a `recv()` on a
  channel that nobody sends on) slept until its deadline, or for ever with
  none. Now every wait of it throws `Cairo\Context\Deadlock` after a second
  or two, uncaught it is a 500, and the log has one line with each place
  where a task waits. It is certain and no guess: it looks at who has the
  channels, locks and tasks that the request waits for, and says nothing
  where a static, another request or code of PHP's still has one, where a
  wait has a timeout of its own, and for the channels and locks that the
  threads share by a name. A request that only waits for a query or a
  sleep is never looked at. It is always on: a wait costs what it did, and
  the look at a stuck request of a Symfony app took under a millisecond.
  `examples/tasks` has one (`/stuck`).

- **`Cairo\Sync\Atomic` and `Cairo\Sync\Map`: values that every PHP
  thread shares.** `Atomic::named('hits')` is an integer and
  `Map::named('rates')` a map that are the same on every thread of the
  server, as Go's `atomic.Int64` and `sync.Map`. An Atomic holds a float
  or a bool when it is first asked for with one
  (`Atomic::named('revenue', 0.0)`, `Atomic::named('open', true)`), and
  takes and gives that type from then on. `load()`, `store()`,
  `add()`, `swap()`, `compareAndSwap()`, and for a map also
  `loadOrStore()`, `loadAndDelete()`, `delete()`, `compareAndDelete()`,
  `range()`, `clear()` and `count()`. Each call is one step, and none
  waits. A value is copied in and out (anything PHP can serialize), a key
  is an int or a string, and what is shared lives for the process: a
  reload of the code keeps it. It is memory outside PHP's `memory_limit`,
  so it is bounded: 1,024 names of a kind, 1 MiB for a value with its key
  and 64 MiB in all, each an exception (`\LengthException`,
  `\OverflowException`). `$app->sharedLimits(names:, value:, memory:)`, or
  `shared:` in cairo.yml, names other limits. An `add()` costs about
  105 ns and a map's `load()` about 217. `examples/shared` has a counter,
  a cache that one thread fills for all, and a value changed with
  `compareAndSwap()`.

- **`Channel::named()`: a channel that every PHP thread shares.**
  `Channel::named('jobs', 64)` is the same channel on every thread of the
  server: what a request on one thread sends, a fiber of any thread
  receives, each value once, with `send()`, `recv()`, `trySend()`,
  `tryRecv()`, `close()` and `foreach` as on any `Channel`. A wait is its
  fiber's alone, ends with its context (a timeout takes no value), and
  with no capacity a send waits for its receiver on whichever thread that
  is. A value crosses as a copy, the first to ask for a name decides its
  capacity (65,536 at most), what is buffered counts against the shared
  limits, and `select()` takes no shared channel yet. A send or a receive
  with room costs about 0.3 µs, where a thread's own channel costs 0.02;
  one that waits costs what a call into Go costs. `examples/shared` has a
  queue of jobs between threads.

- **`Mutex::named()`, `Semaphore::named()` and `Once::named()`: locks
  that every PHP thread shares.** `Mutex::named('rebuild')->with($fn)`
  lets one task of the whole server in at a time, where `new Mutex()`
  lets one in on each thread; `Semaphore::named('exports', 3)` has its
  three permits once for all threads; and `Once::named('settings')` runs
  its function once for the server, the tasks of every thread waiting for
  it meanwhile. They have the methods of a thread's own. A wait is its
  fiber's alone and ends with its context, the waits of one thread are
  served in the order they came, a thread that waits is passed by others
  for about a millisecond at most, and a lock is never left taken:
  `with()` and the end of a task give it back as they do for a thread's
  own, and a request that a fatal error ended has what it held released
  for every thread. A named lock is released on the thread that took it.
  A pair of lock and unlock costs about 0.3 µs, where a thread's own
  costs 0.03, and threads that want one lock all the time pass it on
  without waiting for each other to wake up. `examples/shared` has each.

- **`Once::value()`: a value that is computed once.**
  `$once->value(fn () => loadSettings())` calls the function the first
  time and returns what it returned every time, to every task that asks;
  those that come while it runs wait for it. A function that throws has
  not run, and the next call tries again. With `Once::named()` the value
  is the server's: one thread computes it and every thread has a copy.

- **`defer()`: a call that runs when its function ends, as in Go.**
  `Cairo\defer($fn, ...$args)` runs `$fn` when the function that it is
  written in ends: after a return, after an exception, and also where the
  request is stopped at its deadline, where PHP runs no `finally`.

  ```php
  $lock->lock();
  defer($lock->unlock(...));
  ```

  The last deferred runs first, the arguments are taken at the `defer()`,
  and every deferred call runs whatever became of the others. What the
  function's parameters and variables hold is let go of after them. A
  function, a method, a closure, an arrow function and a generator each
  have their own. PHP's compiler gives the function a hidden variable for
  its calls and a `finally` that runs them, so a function that defers
  nothing pays nothing. In a script outside every function, and in a file
  that is included, the call runs when the script or the request is over.
  It works in every mode, in a folder's scripts and under `cairo php`.
  `examples/defer` has a report that locks, writes and cleans up.

- **`Cairo\Sync\Mutex`, `Semaphore`, `Once` and `Cond`: locks for the
  tasks of a thread.** The tasks of a thread run one at a time and change
  places at a wait, so a lock is for a step that waits in the middle: read
  a value, wait for a query, write it back. `Mutex` (`lock()`,
  `tryLock()`, `unlock()`, `with($fn)`) lets one task in at a time,
  `Semaphore` (`acquire($n)`, `tryAcquire($n)`, `release($n)`,
  `with($fn, $n)`, `available()`) as many as it has permits, in the order
  they came, `Once::do($fn)` runs a function once for the thread, and
  `Cond` (`wait()`, `signal()`, `broadcast()`) has tasks wait for
  something that another task changes. A lock that is free costs about
  30 ns. A wait for one ends with its context, so
  `$ctx->withTimeout(0.2)->run(fn () => $lock->lock())` gives up after
  0.2 s. A lock is never left taken by a task that is gone: `with()`
  gives it back whatever became of the function, also for a request that
  was stopped at its deadline, where no `finally` runs, and a task that
  ends with a lock has it unlocked, with a line in the log. These locks
  belong to one PHP thread: a request on another thread has its own.
  `examples/sync` has each.

- **A race detector: `cairo serve --race`.** In fiber mode the requests of a
  thread share its statics and the services that are made once, and another
  request runs whenever one waits. The detector watches every use of a
  static property of the app's classes, and of the properties of each object
  that more than one task uses, and logs two mistakes with the three lines
  of code that make each: a stale write (a task read a property, another
  task changed it, and the first one writes what it had made of the old
  value), and another request's value (a request keeps something of its own
  in a static or in `$this` of a shared service, and reads what another
  request put there). Each property is
  reported once, and a server that found one exits with status 66 when it
  stops, so a test run against it fails. `CAIRO_RACE=on`,
  `diagnostics.detect_races` in cairo.yml and `$app->detectRaces()` turn it
  on too, and `detectRaces(ignore: ['App\Stock::$left'])` leaves a property
  out. It is for development and tests: PHP's JIT is off with it, and a
  page takes about twice the CPU. A server without it runs none of it. It
  does not see two requests that write the same key of an array in a shared
  property. A report names three uses that happened and is not a proof: a
  request that reads a shared property, waits, and assigns a value that has
  nothing to do with what it read is reported too. `examples/races` has
  each mistake and the code that does not make it.

- **A server names the functions of `disable_functions` that its own PHP
  code calls.** PHP takes a function that the setting names away before
  any PHP code runs, Cairo's own included, and its error comes only with
  the request that first reaches a line which calls it. As a server starts
  it now writes a warning for each such function, with the classes that
  call it (`function=move_uploaded_file "called by"=Cairo\Http\UploadedFile`),
  whether the setting is php.ini's or `cairo.yml`'s. The lists that guides
  for a hardened php.ini give name one of them, `move_uploaded_file`, which
  `$file->moveTo()` calls. `cairo php` writes no such line.

- **A gRPC service is registered by its class alone.**
  `$grpc->service(Greeter::class)` is enough for a class that implements the
  interface that `cairo gen` wrote: the generated code names the service and
  has the compiled `.proto` file, as Go's has, so there is no `proto()` line,
  no service name to mistype and no `.proto` file to ship. An object works
  too (`->service(new Orders($pool))`), and one class may serve two services,
  each registered by its interface
  (`->service(OrdersInterface::class, Shop::class)`). What would fail every
  call stops the server at its start and says what to write: a class that is
  not there, one that implements no generated interface, one whose
  constructor has arguments, a service that is registered twice. Run
  `cairo gen` again to use it: each service gets one more class
  (`GreeterProto`), and code that is generated anew needs the Cairo that
  generated it, or a newer one. `->proto('orders.proto')->service('orders.Orders',
  Orders::class)` works as before, also with the generated code you have.

- **`cairo run`: a PHP file that runs once, as a program, and starts its
  servers itself.** `cairo run file.php` runs a script as `php` does, and a
  file that makes servers as Go runs `main()`: `new Cairo\Http\Server(':8080')`
  and `new Cairo\Grpc\Server(':9000')` are servers of their own, as many as
  the file wants, with no `Cairo\App` and nothing to return. `serve()` waits
  until its server has stopped, so one server is served from the file and
  the others from tasks (`go(fn () => $admin->serve())`), and a task beside
  them is there once, however many PHP threads answer requests. PHP threads
  share no memory: at the first `serve()` each gets a copy of the handlers
  and of the variables they use, and what they are to share has a name
  (`Atomic::named()`, `Map::named()`, `Channel::named()`). What cannot be
  copied (an open database connection, a file, a variable by reference)
  stops the program at `serve()`, with an error that names the handler, the
  variable and what to use instead. A handler can be written anywhere,
  several on one line and one inside another too. With `--threads 1` nothing is copied and
  everything is shared, on one CPU. `offload()` runs its job in place in a
  script, and in a program until its servers have started. On SIGTERM the servers answer what is in
  flight, the code after `serve()` runs, and what those requests deferred
  is finished before the process ends; an exception that nobody
  catches, in the file or in a task of it, ends the program with status 255
  once the requests in flight are answered. `--watch`, SIGUSR1 and `cairo
  admin reload` start it anew in place, and under `--watch` a program that
  ended by itself, with an error or without, runs again at the next change.
  In a program's servers `fastcgi_finish_request()` and `headers_send()` are
  there as in any server, and `PHP_SAPI` is `cairo` in a handler where it is
  `cli` in the program's own code. A folder is served as `cairo serve`
  serves it, and so is a file that returns a `Cairo\App`; `cairo serve` and
  `cairo php` work as before, and `cairo serve`, which is what the images
  start, runs a file that makes its own servers as `cairo run` does. `examples/run` has two HTTP servers, a gRPC
  server, a background task and a script, and the other examples are
  programs too: none has a `Cairo\App` any more, but `examples/serve`, which
  shows how a framework's runner serves one. `CAIRO_SCHEDULER=off cairo run
  worker.php` runs a script with no fiber scheduler, for a library with an
  event loop of its own, and refuses a file that makes servers.

- **`cairo run --mode fiber|isolated|classic`.** How the servers of a program
  run requests, chosen when it starts: many at once on a PHP thread (the
  default), one at a time on each thread with the app in memory, or each in
  a fresh PHP, as PHP-FPM does. `--mode classic` also serves a file that
  makes no servers (`cairo run --mode classic public/index.php`): each
  request runs it. A folder is served that way without the option. It takes
  the place of `app.mode` in cairo.yml; code that sets another mode itself
  is refused, with both places named, because code that asked for one mode
  may not be right in another. A folder in another mode than classic is
  refused too, and so are options and arguments that stand after a folder
  or a served file, which were ignored without a word.

- **The waits of a script hold only the task that waits.** Reading standard
  input, a terminal or a pipe (`fgets(STDIN)`,
  `file_get_contents('php://stdin')`, `SplFileObject`), opening a named pipe
  whose other side is not there yet, and `pcntl_wait()`, `pcntl_waitpid()`
  and `pcntl_waitid()` let the other tasks of a script, and the other
  requests of a server's thread, run meanwhile, and end with their task's
  context. `blocking()` takes any of them back, as for every function on
  that list.

- **`Cairo\Signal` and `$server->shutdown()`: a program stops its servers
  itself, as a Go program does.** `Signal::notify($channel, Signal::TERM,
  Signal::INT)` has those signals sent on a channel, and Cairo then does
  nothing of its own for them. `shutdown()` on an HTTP or gRPC server of
  `cairo run` stops that server: it answers what is in flight (`--grace`),
  its `serve()` returns, and `shutdown()` with it, while the other servers go
  on. So a program can stop its servers in the order it wants, finish a job
  between two of them, or stop because a request asked for it on a
  `Channel::named()`. A signal that comes while the program computes waits in
  the channel, nothing interrupts the code, and pcntl is not needed.

- **`Cairo\Config`: a program sets what its whole process has.** `Config::threads(8)`,
  `Config::maxMemory('256M')`, `Config::concurrency('isolated')`: the
  settings that `Cairo\App` has for the process, under the same names, for a
  file that `cairo run` runs, which has no `App`. They count for the servers
  that start after them, and `hooks()`, `nonBlocking()`, `blocking()` and
  `timeSlice()` for the program's own tasks from the call on, in a script
  too. `cairo.yml` sets most of them without code; a setting that is in both
  places is an error that names the two, and an option of `cairo run`
  (`--threads`, `--time-slice`, `--race`) wins over either. A call after the
  servers have started, or in a request, is an error.
  `Config::configured('threads')` says whether a setting has a value already,
  for a package that sets what the app left open, and `Config::mode()` which
  mode the handlers run in (`'fibers'`, `'isolated'` or `'classic'`),
  whichever place set it. A script that found a
  race with the detector on exits with status 66. `Cairo\handle()` declares
  a handler that Go and Rust code calls, as `$app->handle()` does.

- **`hooks`, `non_blocking` and `blocking` in cairo.yml.** Which of PHP's
  waits suspend only their fiber, and the extensions that an app lists with
  `nonBlocking()` and `blocking()`, can be set without code: `hooks: {curl:
  false}` turns one hook off and `hooks: false` every one, and an entry of
  `non_blocking` is a name (`my_ext`) or a name with its level (`name`,
  `concurrent`, `max`, `per_connection`). As with every setting, one that is
  in the file and in code is an error that names both places. An older Cairo
  CLI or runtime refuses the three keys as unknown.

- **`new Http\Server()` and `new Grpc\Server()` with no address** listen where
  the first server of their kind in cairo.yml does, with its settings, as
  `$app->http()` does for a declaration. The address is written once, and
  `cairo run --listen` changes it.

### Changed

- **Lists and structs that a Go function returns cost PHP less.** PHP made
  the name of every field again for every row. Cairo now keeps the names of
  each struct that a native function returns, and a row is a copy of them
  with its values put in. A field of a Go struct is read and written at its
  place in memory, without reflection, and a result of up to 16 KiB (was 4)
  needs no memory of its own. A list of rows with four fields takes over a
  third less time up to 45 rows (40 rows: 252 ns a row to 159) and less
  than half from 50 rows on (100 rows: 371 to 140). A function that waits
  and returns 50 rows went from 30 to 19 µs, and a call that passes a
  struct is 5 to 12% faster. PHP gets the same arrays as before.

- **`offload()` jobs that follow one another no longer pay two thread
  wake-ups each.** A thread that sent a job, and an offload thread that sent
  a result, looks for what comes back for a few microseconds before it
  sleeps, as a thread already does for what it gave Go. Short jobs in a row
  went from about 26 µs each to about 3, and a request that makes ten of
  them is answered 1,920 to 3,110 times a second on one connection. A thread
  whose jobs take longer than the look leaves most looks out, so jobs of
  50 µs and more cost what they did.

- **Cairo's own C code finds PHP's globals without a call.** PHP keeps its
  globals once for each thread, and every read of one in Cairo's C code
  (the scheduler, the waits, the channels, the hooks) was a call that asked
  the C library for the thread's copy. It is a read of a thread-local
  pointer now, as in PHP's own code: where PHP is linked into the binary
  the pointer is PHP's, and where PHP is a library of its own (the native
  image) the binary has one, as an extension that PHP loads has. A round
  trip between two fibers over a channel is a fifth faster (5,639
  instructions to 4,655), a task a tenth; a page of a framework, which
  switches a few times a request, measures the same.

- **A fiber that begins to wait switches straight to the next one that is
  ready.** It went back to its thread's loop, which took the next fiber
  off its list and switched to that: two switches where one does, each
  with what PHP and Cairo do around a switch. Now the fiber that waits
  makes the one switch itself, for every wait of Cairo's (a channel, a
  sleep, a socket, `await()`, a call into Go), and the loop still has its
  turn after 64 of them, for the timers and for what Go has for the
  thread. Nothing changes for an app: the fibers run in the order they
  became ready, as before, and a fiber of the app's own (`new Fiber`) is
  switched to from the loop as before. A round trip between two fibers
  over a channel is another fifth faster (4,655 instructions to 3,642).

- **A wait keeps less of its request in the thread's tables.** A thread
  finds the waits of a request by a list that now stays for the request's
  next wait, where each wait added a place to a table and deleted it, the
  timer of a wait that ended early goes with it when it is the newest, and
  a wait under a deadline asks whether the deadline is past of the time its
  fiber got the thread, not of the clock. A round trip between two fibers
  on a channel runs 3,285 instructions where it ran 3,590 (about 280 ns
  for 300), and one in a request with a deadline 3,471 for 3,755 (about
  290 ns for 360). A fiber that computed past its deadline and then waits
  gets the deadline's exception from the thread's next turn, a moment
  later than before.

- **A request on a quiet server gets its answer without two thread
  wake-ups.** A PHP thread queues its answer for one goroutine, which wakes
  and hands it to the goroutine of the request, which wakes in turn. Where
  a request is the only one in flight and the machine has two CPUs free,
  its goroutine now takes what the threads queue itself for up to 50 µs
  before it sleeps. On 4 CPUs a small page on one connection is answered
  14,600 times a second where it was 10,000 (median 64 µs for 94, and
  106 µs of CPU a request for 147), and 21,200 times for 18,700 on two
  connections. From four connections on, on a page of 200 µs of PHP and on
  a machine of one or two CPUs nothing looks and nothing changes.

- **A sleep costs a third of what it did.** `Cairo\sleep()`, and PHP's own
  `sleep()` and `usleep()` in a fiber, asked the fiber's context in PHP
  for its request, whether it had ended and its deadline before the C
  function that parks the fiber was called, and again afterwards. For a
  fiber of a request that is now one function in C, which reads the
  context itself, as a channel's `recv()` and `send()` do (a sleep among
  64 fibers: 5,512 instructions to 1,762). And a fiber that waits on a
  channel takes the wait's memory from the wait before it where it made
  and freed some each time (a round trip between two fibers: 3,857
  instructions to 3,662).

- **`select()` costs a third of what it did.** `Cairo\select()` checks its
  cases, takes the one that can go and waits in C now, with a place for
  each case on its channel and no object or table made for the wait: a
  round trip between two fibers through `select()` with two cases on each
  side measured 2.7 µs and measures 0.9 (Go: 0.63). Three things are
  another answer than before. Of two cases on the same channel, the first
  one in the array is first in line while both wait (it was the last). A
  send is `[Channel, value]` with the indexes 0 and 1, and an array with
  other keys is refused. And `select()` no longer draws from `mt_rand()`'s
  sequence, so a script that seeds it gets the same numbers with a
  `select()` in between.

- **A `publicDir()` costs a route's request half of what it did.** The
  folder is asked about every GET of the app before its routes, and nearly
  all of them are no file: the server now asks the kernel once about the
  first part of the path, and only a name that is there goes through the
  rules for a file and the folder's `os.Root`. Nothing is remembered, so a
  file is served from the moment it is there, and what is served is the
  same. Measured for a request that is a route's: 0.7 to 0.9 µs and 9
  allocations before, 0.3 µs and 1 now; in a server under load, 1.6 µs of
  a Symfony page's request before and 0.8 now.
- Cairo's C that works on PHP's values has a layer that says who frees what
  (`internal/core/own.h`). In a file on it the compiler refuses a free, a
  count or a copy by hand, memory knows its size, and a reach past its end
  ends the PHP request with a fatal error (`cairo: C code reached for
  element ...`) before a byte is touched. A loop over a PHP array holds the
  array until it is left (`own_walk.h`), and PHP's own loops do not compile
  there. The socket code of PHP's streams and their TLS options, the hooks
  of PHP's functions and of its environment, persistent streams, the
  signals of `cairo php`, a script that is served with no declaration,
  what a thread keeps of a request's session, the curl hook, the
  statements a pgsql connection keeps, PDO's persistent connections and
  transactions, the last errors of a call, the time slices, the encoder
  of what PHP hands to Go, a native function's call and the PHP function
  of each, the waits of listed extensions, their gates and the free
  handlers of their objects, PHP's command line, the messages between
  Go and the PHP threads (a thread's loop, the answers, offloaded jobs and
  the requests that C serves), the waits of a PHP thread (its parked
  fibers with their timers, and the sockets it watches),
  `Cairo\Channel`, the fibers of a thread that are idle or ready to go
  on, what a thread keeps for each request of the registered statics
  and ini settings, the worlds (`Cairo\World`), what Cairo keeps for
  each fiber, the output buffers a fiber left open among it, Cairo's
  own SAPI with the start of PHP's threads, the queue of the requests
  that wait for a thread in isolated and classic mode, the boundary to an
  app's Rust library, libc's calls that a fiber waits for on a goroutine
  and `popen()` are on it: every C file of Cairo that works on PHP's
  values or asks libc for memory. An app sees no change.

- **A route's `timeout()` costs a request half of what it did.** The
  middleware gave every request a timer and a context of the standard
  library's that ends with it: eight allocations, for a deadline that
  nearly no request reaches. The request's context now says when it ends
  and becomes the standard library's own the first time something asks
  whether it has ended, and the engine, which waits for PHP's answer,
  watches the deadline with a timer it keeps from one request to the
  next. A request ends at its deadline, when its client leaves and when
  its handler returns as before, and anything that asks the context gets
  what it got. Measured in a server under load: 2.5 µs of a Symfony page's
  request before and 1.2 now.
- **The servers of an app stop together.** On SIGTERM, and before a
  restart, every server of a declaration stops taking connections at once,
  and each has the whole `--grace` for the requests it has. They stopped
  one after another: the second took new requests while the first waited
  for its last one, and a request that took all of the grace time left the
  requests of the next server none. A request in flight that calls another
  server of the same app over the network is refused from then on.
- **A cached answer keeps to its own `Vary`.** An answer of a route with
  `cache()` whose `Vary` names a request header that the route's `vary:`
  does not list is no longer kept, nor shared with the requests that waited
  for it: the cache's key does not have that header, so the first client's
  language went to everybody. The log says once for each route which header
  to add to `cache(vary: [...])`. `Accept-Encoding` counts only where PHP
  encoded the body itself.
- **Large bodies are copied less.** From 16 KiB on, PHP reads a request's
  body out of the memory the server read it into (one copy where there were
  two), and an answer's body goes to the client straight out of PHP's own
  string, where it was copied first. What a client does not take at once is
  copied then, so a slow client never holds PHP's memory or its thread.
  Against the same build without it, on 2 CPUs with 64 connections: answers
  of 1 MiB 23% more requests a second and of 128 KiB 44%, a request body of
  1 MiB 23%, 64 KiB 3 to 5% in both directions. Classic mode goes as
  before, and so do answers over HTTPS or HTTP/2 and those under
  `compress()`.

- **A client that waits under overload gets its answer.** While the newest
  waiting request goes first (`newestFirstAfter()`, on by default), every
  fourth turn is now the oldest's. Before, clients that wait however long
  it takes, as most load tests and many services do, left the requests at
  the old end of the queue waiting until their timeout: a few of them were
  answered with a 504 after 30 s, beside a median of milliseconds. Where
  clients give up while they wait, the oldest is the one that is about to,
  so each request that leaves the queue takes one turn from the oldest, and
  a server that gets more than it can run gives as many good answers as
  before.

### Removed

- **The Mercure hub.** `$http->mercure()`, the class `Cairo\Http\Mercure`
  and `mercure_publish()` are gone, with the build tag `nomercure`, the
  build argument `CAIRO_TAGS` and the option `--mercure` of the builder. No
  code under the AGPL-3.0 is in a binary of Cairo any more, and 15 Go
  modules fewer are. A `server.php` that calls `$http->mercure()` fails at
  start. Topics (`Topic::publish()`, `Response::eventsFrom()`,
  `WebSocket::subscribe()`) are Cairo's own way to live updates that hold no
  fiber; an app that needs the Mercure protocol runs a hub as a server of
  its own.

### Fixed

- **Objects that wait while PHP serializes them no longer crash the server**
  (fiber mode, also in 0.20.0 and older). When two requests of a PHP thread
  were in `serialize()` or `unserialize()` at the same time, each inside a
  `__serialize()`, `__sleep()`, `__unserialize()` or `__wakeup()` that waited
  (one that connects to a database, say), PHP went on in memory that was
  freed. Two `array_multisort()` of objects whose `__toString()` waits did the
  same. Two `usort()` whose comparisons wait were asked about each other's
  values, and `preg_replace_callback()` could lose or mix matches beside one
  with a pattern of 32 groups or more. Inside `array_multisort()`, and inside
  the callback of such a pattern, PHP's own waits hold the thread now, and
  Cairo's own (`Cairo\sleep()`, a channel) throw a `FiberError`.
- **What a function of PHP's keeps for its next call is each request's own**
  (fiber mode, also in 0.20.0 and older). PHP keeps it once for the thread,
  so a request that waited between two calls, or whose time slice ended
  there, went on with another request's: the text that `strtok()` cuts,
  `http_get_last_response_headers()`, the fields that
  `output_add_rewrite_var()` adds to forms, the directory of a `readdir()`
  with no argument and the seed of `mt_srand()`. The thread's next request
  finds none of them either, in isolated mode too. `mb_ereg_search_*()`, whose
  text cannot be kept apart, throws a `RuntimeException` where another request
  took it over.
- **An error handler that a request sets is for that request** (fiber mode,
  also in 0.20.0 and older). Where the code between `set_error_handler()` and
  `restore_error_handler()` waited, the handler had the errors of the other
  requests, and lost its own to theirs. And an app's handler that waited (it
  wrote the error to a database) could be gone for every request after it.
- **`is_file()` and its kin see that a file has gone.** PHP remembers the file
  it looked at last. Under PHP-FPM that ends with the request; a thread of
  Cairo's in fiber or isolated mode answered `true` for it until it looked at
  another file.
- **A class that one request is loading is there for the others.** Where its
  autoloader waited, another request that asked for the class meanwhile got
  "Class not found" (fiber mode).
- **PHP 8.3: destructors can use databases, sockets and sleeps** in fiber mode.
  PHP before 8.4 lets no fiber switch in a destructor, and those waits failed
  with a `FiberError`. They hold the thread there now, as they do in a
  handler of `pcntl_signal()` in a script with several fibers.
- A request whose client has left goes on giving way to the other requests
  of its PHP thread at the end of each time slice. It kept the thread for
  itself until its deadline: a page that computes for 10 seconds, closed by
  its visitor, held every other request of that thread for as long.
- **A download or a copy from one stream to another holds only its own
  fiber on PHP 8.6.** `copy('https://…', $file)`, `stream_copy_to_stream()`
  from a socket and `file_put_contents($file, $stream)` kept every other
  request of the PHP thread waiting until the last byte had come: PHP 8.6
  hands both ends to the kernel (`splice()`, `sendfile()`), past the waits
  that Cairo knows. PHP 8.5 and older were not affected.
- **`stream_copy_to_stream()` from a file to a pipe copies the whole file on
  PHP 8.6.** PHP 8.6.1 stops after 64 KiB and reports that as the length, also
  under its own command line; under Cairo the rest follows.
- **Code that calls itself without end could crash the server when it ran
  out of memory.** PHP reads the line that runs for its error, and in the
  middle of some opcodes that place holds what the memory had before: the
  process could end with a segmentation fault. A folder's script with
  endless recursion did that on its fifth request. It is that request's
  error now.
- **A stream that begins in the moment the server stops is not cut at once.**
  A request in flight whose streamed answer begins after the stop has 5 s to
  send it. One that began just as the stop did could be refused its first
  piece, so its client got an empty answer.
- **`exit()` in a handler no longer ends its PHP thread.** It ends the
  request, in every mode, with what the handler wrote until then as the
  answer. Before, the client got a 500, the thread's other requests too, and
  a new thread had to boot the app. `dd()` in a Laravel app shows its page
  now. `exit()` in a task ends the task. With `--threads 1` it no longer
  ends the program.
- **`header()`, `setcookie()` and `http_response_code()` beside an answer
  that the handler returns were lost in isolated and classic mode.** They go
  out with it now, a session's cookie among them. What a `Response` names
  itself, its status and its headers, counts.
- **A `server.php` that sets the session's settings or its save handler
  logged "headers have already been sent" at each start.** PHP refused them
  on the thread that boots the server, and took them on the others.
- **`php://input` of a request with a form was empty in isolated and classic
  mode.** It is the request's body, as under PHP-FPM.
- **A request that waits for an SQLite lock no longer stops the thread.**
  SQLite waits for another connection's lock by sleeping and looking again,
  and that sleep held the PHP thread. When the request that had the lock ran
  on the same thread, it could not go on and give the lock back, so both
  stood still until SQLite's timeout, a minute with PDO's default, and then
  one failed with "database is locked". Only the waiting task sleeps now,
  through PDO and through the `sqlite3` extension, with no line in the app,
  and a wait ends when its request's deadline does. Reading, writing and
  syncing the file stays on the thread, so a commit costs what it did.
  Once connections share a cache (`cache=shared`), SQLite's waits hold the
  thread as before, also when `nonBlocking()` names SQLite, where such
  connections could hang the thread for good.
  `blocking(['pdo:sqlite', 'sqlite3'])` brings the old behaviour back.

- **PHP code can open a server on a Unix socket.**
  `stream_socket_server('unix:///run/app.sock')` failed with "Failed to
  parse address", in a server and in a script, and so did a connect to a
  Unix socket that PHP makes itself (`STREAM_CLIENT_ASYNC_CONNECT`, or any
  with `CAIRO_SCHEDULER=off`). PHP tells a Unix socket from a TCP one by an
  internal table of the stream, which Cairo replaces to have the stream's
  waits suspend only their fiber. Both work now, and accepting a client and
  reading from it suspend the fiber as they do for TCP.

- **A program ends with the exit status that a shutdown function sets.**
  `cairo run` ended with status 0 where a function of
  `register_shutdown_function()` called `exit(3)`, as Symfony's error
  handler does to report a failure. It ends with 3 now, as PHP and
  `cairo php` do, also after a server has stopped.

- **A session is saved before its answer goes.** Isolated and classic mode
  sent the answer of a request first and wrote its session
  (`session_start()`) after it, so a visitor's next request could be served
  by another PHP thread that still read the old session, and what the first
  one stored was lost. PHP's own files hide this, because they lock the
  session; a save handler with no lock (Redis by default, most of an app's
  own) did not. In isolated mode a save handler that waits, for a server on
  the network, could store nothing at all: its wait was refused, because the
  request had ended. The session is written and closed first now, as under
  PHP-FPM, also for a request that is past its deadline or whose client
  left, which has 5 seconds for it. A save handler that fails is told in the
  log, and the page goes out. What a request changes in `$_SESSION` after
  its answer (`Context::defer()`) needs a `session_start()` of its own.

- **`session.auto_start` works in classic mode and for a folder.** With
  it on, the answer of a script and of a classic handler had no session
  cookie, so each request began a new session and a visitor lost the one
  before; the session's `Cache-Control` was missing too. The cookie and the
  headers go out now, and a classic handler has the session of the visitor
  who asks (and the save handler that `server.php` set), as in isolated
  mode. Cairo's own PHP threads no longer begin a session as they start,
  which left one that nobody uses in the store for each of them. A program
  of `cairo run` begins none by itself.

- **A task that goes on after its request is no longer cut while it
  sleeps.** A task under `withoutCancel()` may run on once its request was
  answered. When its PHP thread ended meanwhile, Cairo waited for such a
  task only where it waited for Go: one that slept, or read a pipe or a
  socket with PHP's own functions, ended in the middle of its work with
  nothing in the log. That is at every stop, where a thread is replaced
  (`maxRequests()`, `maxMemory()`, a reload), and in classic mode at the end
  of every request. The thread now ends after the task, which has the
  seconds it asked for, and at a stop no more than `--grace`. A task of
  `Context::background()` belongs to no request and is not waited for.
  In classic mode the thread takes its next request once the task is over.

- **A script past its deadline can no longer end the server with its
  shutdown function.** Where a script of a folder or of `scripts()` had
  registered a function of PHP's own for its shutdown
  (`register_shutdown_function('some_function')`) and that function was
  still running past the request's deadline, the server crashed as it
  returned. 0.20.0 has this bug too.

- **A wait of such a script ends with `Cairo\Context\DeadlineExceeded`.**
  Where the script had used no class of Cairo before, about every second
  wait that the deadline ended threw a plain `Exception` with the same
  message, so a `catch (DeadlineExceeded)` did not take it. 0.20.0 has this
  bug too.

- **One class can serve two gRPC services that both have streaming
  methods.** The interface that `cairo gen` wrote for each had a constant
  `STREAMING`, and PHP refuses a class that gets one constant from two
  interfaces. The list is in the service's own class now
  (`OrdersProto::STREAMING`). Run `cairo gen` again.

- **A script that takes its signal handler off, or puts another in its
  place, is no longer ended by that signal.** Cairo brings a signal to the
  script's thread with a second one, which could come when the script had
  handled the signal already and had given it back (`SIG_DFL`) or had
  ended: the script then ended as if it had no handler, sometimes after it
  had printed all of its output. A signal that arrived while
  `pcntl_signal()` replaced a handler did the same, and so did one that was
  still on its way when the script took the handler off, also from inside
  the handler, or ended. Such a signal is now dropped, as under PHP. `cairo
  php` of 0.20.0 has this bug too.

- **A server that starts anew because a PHP thread died does not wait for
  that thread.** Where a request ended its thread and none could start in its
  place (`server.php` declares something else by now, or opcache asked for a
  restart), a request that was given to the dead thread meanwhile waited for
  an answer that could not come, and the new start with it, for the whole of
  `--grace` (30 s). Such a request is answered with an error at once.

- **`nonBlocking()` with an extension that has an interface no longer
  crashes the server.** With `json` or `session` on the list, for example,
  the first class of the app that implemented `JsonSerializable` or
  `SessionHandlerInterface` after the server had started ended the process
  with a segmentation fault.

- **A `streamBody()` route leaves its connection as it was.** A request of
  such a route that had no body, and whose client took more than a second to
  read the answer, left the connection with an ended context: its next
  request was answered with an empty 200, because the server took it for one
  whose client had left. No deadline is set any more for a body that has
  ended, and a piece of a body that arrives in the moment its read is ended
  is no longer dropped.
- **A request with nobody to answer is not answered.** For a request whose
  client left before PHP answered, Cairo wrote nothing, and Go's server then
  sends an empty 200, which a client that had closed only its own side read.
  The connection is closed instead, for a Rust route too.
- **The access log, the metrics and the traces tell the status that a
  request was answered with.** After `earlyHints()` the access log said
  103, and an answer that broke off after its head (a stream whose handler
  failed) was in neither the log nor the metrics, and its span had no
  status. Such an answer counts with the status it began with, a request
  that nobody answered with 499, and a WebSocket's handshake with 101 in
  the metrics too, where it was 200. A file that is served under
  `accessLog()` goes from the disk to the connection without a copy.
- **A gRPC stream's `recv()` under a time limit loses no message.** A
  message that arrived in the moment its `withTimeout()` passed was taken
  off the stream and dropped, with no error: the next `recv()` had the
  message after it. The same moment dropped a connection that
  `Listener::accept()` or `Cairo\Net\dial()` had just made and a datagram of
  `readFrom()`. Two tasks that receive from one stream no longer drop each
  other's messages either.
- **`Cairo\Net` reads no bytes at once.** `readExactly(0)` and `read(0)`
  waited for the peer and then returned up to 64 KiB of what came next: a
  protocol that sends a length and then so many bytes lost its place at the
  first message with an empty body. Both return `''` now without touching
  the connection.
- **A `Cairo\Net` read whose time was up keeps what it had taken.** After a
  `TimeoutException` the bytes that had arrived of the line or the message
  were gone, and the next read began in the middle of it. They are the next
  read's now.
- **Tasks that wait on one `Cairo\Net` socket each have their own time
  limit.** `Listener::accept()`, `readFrom()` and the reads of a connection
  shared one deadline, the one that was set last: a task with no limit
  could end with another's timeout, and one with a limit could wait for
  ever.
- **`PacketConn::writeTo()` reaches the path of a `unixgram` socket**,
  where it answered `io` for every address, and its `$timeout` covers the
  lookup of a name.
- **What a PHP thread had open in `Cairo\Net` and `Grpc\Client` streams is
  closed when a fatal error ends it.** PHP runs no destructors then, so a
  connection, a listener or a stream that the thread's code held stayed
  open for as long as the server ran.
- **An output buffer that may not be removed no longer stops a PHP thread.**
  In isolated and classic mode a request that left such a buffer open
  (`ob_start(null, 0, 0)`) kept its thread busy for ever. And a request
  whose output callback threw at its end left what it had printed on its
  thread, where a later request could send it: every buffer now ends with
  its request, as under PHP-FPM.
- **A request that passes PHP's hard memory limit no longer blocks the
  requests after it.** PHP 8.3.38, 8.4.29, 8.5.14 and 8.6.1 take a lock of
  the whole process before they exit there and never release it. Under
  Cairo the process goes on, so from then on every request that made a
  temporary file, or passed the limit too, waited for ever with its PHP
  thread, until no thread was left to answer. The temporary files of the
  other requests in flight were removed as well. Both are left out now
  where only the request ends. Cairo 0.19.0 and 0.20.0 have this bug.
- **A system clock that is set no longer ends the requests in flight.**
  Go told a PHP thread a request's deadline as a time of day, and PHP read
  the clock again to count what was left. When the system's clock was set
  forward by the server's timeout or more while the server ran (a virtual
  machine that was paused has its clock put right by its agent, as Colima,
  Docker Desktop and WSL do after the host slept; a snapshot that is
  resumed; an admin or a time daemon that steps the clock), every request
  in flight and every one that waited for a thread was past its deadline at
  once: a burst of 500s and 504s in one second, each a
  `Cairo\Context\DeadlineExceeded` from wherever the request waited next (a
  pool's connect, a `PDO::prepare()`, a write to the log), with the
  connections of its pool dropped
  ([#288](https://github.com/cairophp/cairo/issues/288)). With the clock
  set back, a request and what it asked Go for under `withTimeout()` had
  that much more time than they were given. A deadline is now a
  time on the clock that nobody sets (`CLOCK_MONOTONIC`, PHP's `hrtime()`),
  from the server's timeout to the context that PHP code derives and the
  operation in Go under it: a request has the time it was given, whatever
  the time of day does. `Context::deadline()` still answers a time of day,
  the one that the clock has for the context's end when it is asked. The
  same for a script that a folder or a declaration of scripts serves, and
  for a native function in Rust, whose `Context::deadline()` and
  `remaining()` follow the clock as it is when they are called.
- **A pool retires a connection on time when the system's clock is set
  back.** `Cairo\Pool` counted `maxLifetime` and `maxIdleTime` by the time
  of day alone, so a connection lived that much longer than its limit when
  the clock was set back, past the timeout of its server that the limit is
  there for. An age is now counted by the time of day and by the clock that
  nobody sets, and the older of the two counts, so the time a machine was
  suspended still counts as well.
- **The blocking detector and the choice of a thread no longer follow the
  time of day.** Since when a PHP thread runs was a time of day, which the
  thread wrote and Go read. A thread that ran PHP while the clock was set
  forward looked like one that had run for as long as the clock was set
  by: `detectBlocking()` reported it (`kept its PHP thread busy for
  35001ms`), and new requests were passed to other threads as for one that
  is stuck, until it next came to its loop. With the clock set back, a
  thread that was kept was not reported, and it took new requests as one
  that would be back in a moment. A wait that was under way then was timed
  wrong for the slow log by as much. All of it is counted on the clock
  that nobody sets.
- **A destructor that PHP's collector runs can wait.** An object that only
  the collector frees has its destructor run wherever the collection
  happens. Before PHP 8.4, PHP lets no fiber switch meanwhile, and a
  `sleep()`, a read of a socket or a pipe, a connect or a lookup of a name
  in such a destructor threw `FiberError`; from PHP 8.4 on, a call there of
  an extension that takes turns threw `LogicException` while another fiber
  was inside the extension. Such a wait now holds the thread, as the wait of
  an object that the collector frees does, and ends at the deadline of its
  context; the call of an extension that takes turns is made without
  waiting for its turn. Cairo's own waits (`await()`, a channel,
  `Cairo\sleep()`) still throw there before PHP 8.4, as `Fiber::suspend()`
  does.
- **A start that fails leaves no folder behind.** The server writes its
  own PHP files into a folder of the temporary directory
  (`cairo-runtime-*`) and removes it when it stops. A start that failed, on
  a server file that throws or an address that is in use, left the folder
  there, one for each try.
- **A setting that code sets and puts back stays with its block under
  time slices.** A library sets something of the thread's (`ini_set()`,
  `libxml_use_internal_errors()`, `mb_internal_encoding()`, `bcscale()`,
  `date_default_timezone_set()`, `setlocale()`, a seed, the collector's
  switch), works without waiting and puts back what it found. A slice that
  ended inside such a block let another request find the block's value as
  the one to put back, and the thread kept it. A fiber that changed one of
  these now keeps its turn until it waits, as it does with no slices. A
  call that sets the value that is already there keeps no turn where the
  function tells (`ini_set()`, `set_include_path()`, `bcscale()`,
  `libxml_use_internal_errors()`). A request that changes a setting and
  then computes for long is not sliced until its next wait:
  `Cairo\sleep(0)` after the block gives the turn back.
- **A start removes the folders of servers that ended without stopping.**
  A server that is killed or crashes removes nothing, so each left its
  `cairo-runtime-*` folder (51 files) in the temporary directory. A server
  now holds a lock on its folder for as long as its process lives, and a
  server that starts removes the folders of its own user whose lock is
  free, and logs how many. The folder of a server that runs is never
  touched, and neither is one that an older version left, which says
  nothing of a lock.
- **`SERVER_NAME` of an IPv6 host is the address in its brackets.** For a
  request to `[2001:db8::1]:8080`, `$_SERVER['SERVER_NAME']` was cut at the
  address's first colon (`[2001`). It is the Host header without its port:
  `[2001:db8::1]`.
- **gRPC messages that a legal proto and PHP disagree about.**
  - A `double` or `float` that is `NAN` or `INF` crosses both ways. It was
    refused on the way out ("NaN and Inf have no JSON form"), and on the way
    in a generated class made it `0.0` without a word.
  - PHP's `[]` is an empty message, map or `google.protobuf.Struct` wherever
    the proto has one, at any depth; an empty Struct was refused.
  - A method whose request or reply is a `google.protobuf` type can be
    implemented and called: `cairo gen` writes `mixed` for the types whose
    value is no array (`StringValue`, `Timestamp`, `Value`), and
    `Cairo\Grpc\Client`, `ClientStream` and `ServerStream` take and return
    such a value. Everything said `array` before, and each call failed.
- **`.proto` files of one name.** A gRPC server or client given
  `eu/shop.proto` and `us/shop.proto`, or two files that each import a
  `types.proto` of their own, did not start ("already registered") or used
  the first one's types for both. Each file is now read from its own
  directory, and the same file reached in two ways is one. A type that two
  files define in two ways is an error with the type's name.
- **`cairo gen` writes classes that PHP can load, for more protos.**
  - An enum with `allow_alias` reads every name of a number; the first of
    two was "unknown", and a request with it ended with INTERNAL.
  - A field named `this` is the property `$PBthis`; the class was a fatal
    error.
  - Two messages, or two methods of a service, that differ only in case are
    refused with both names, where one was written over the other or the
    second to load was a fatal error.
  - A message with the name of a service's client or interface
    (`OrderClient` beside the service `Order`) keeps it, and the service's
    class is `PBOrderClient`; the client was missing without a word.
- **`getNotify()` in two fibers at once leaves no mark behind.** While a
  fiber waits in `getNotify()` of pdo_pgsql, its wait is taken for libpq's
  and suspends the fiber. Two fibers of a thread that waited at the same
  time could leave that mark on one of them for good, and waits of that
  fiber that have nothing to do with PostgreSQL were then treated as
  libpq's. The thread now keeps a list of the fibers that are inside.
- **`Cairo\Net\dial()` checks a TLS server with php.ini's authorities.**
  Where its options name no `cafile` and no `capath`, a `tls` dial takes
  php.ini's `openssl.cafile` and `openssl.capath`, as a stream of PHP's
  does. It took the system's authorities alone, so an app that trusts a CA
  of its own through php.ini could not reach its servers with `dial()`.
- **A read or a write on a socket pair suspends only its fiber.** The two
  streams of `stream_socket_pair()` and a `'socket'` of `proc_open()` are
  read and written with PHP's stream functions (`fread()`, `fgets()`,
  `fwrite()`, `stream_get_contents()`, `file_put_contents()`), whose waits
  held the PHP thread: two tasks that talked over a pair waited for each
  other until the socket's timeout. They wait with the fiber now, as on a
  pipe, for as long as the stream's own timeout says.
- **A wait that holds its thread lasts its whole time.** Go's runtime
  handles nearly every signal and sends its threads one to preempt them,
  and a handler that runs ends a sleep, a `poll()` or a `select()` of the
  thread early: `sleep()` returned the seconds that were left,
  `stream_select()` warned of an interrupted system call. Such a wait is
  now made again for the time that is left, as under PHP, where those
  signals are ignored. A signal that the script handles and PHP's own
  timer (`max_execution_time`) end a wait as before.
- **A gRPC client shows the certificate that its files hold now.** A
  `Cairo\Grpc\Client` keeps its connection for the life of the server, and
  the files of its `tls` option (`cafile`, `cert`, `key`) were read when the
  connection was made. They are now read for each handshake, so a
  certificate that was renewed, or an authority that was replaced, is the
  next handshake's with no restart. The connections that a server keeps
  for its clients are bounded too: at 1,024, a new target takes the place
  of connections that have had no call for half an hour, and is refused
  with UNAVAILABLE when there is none.
- **A script's answer has its status whether or not it streams.** An
  answer that is sent as it is written (`flush()`, or more than 1 MiB of
  output) took only a status from 200 to 599: with any other, a script
  served as PHP-FPM serves it answered an empty 200, and `flush()` threw
  in a declared app, where the same answer in one piece went out with its
  status and body. A stream now has every status that an answer in one
  piece has, `Response::stream()` too, and a number that is no status is
  the same 500 either way.
- **A task that is started after its request has the request's values.** A
  task that goes on after its request (`withoutCancel()`) and then starts a
  task with `async()` had that one run with the values `server.php` set, and
  each such task left a set of values in the thread's memory until the
  thread ended. The new task now runs with the request-local statics and
  ini settings of its request, which go when the last of its tasks has.
- **A request-local static that is registered from a destructor after a
  request is refused.** `RequestLocal::register()` and a request-local ini
  setting are for before the thread's first request. A registration is now
  refused for as long as the values of any request exist: also once the
  request has ended, while a task of it still runs or its values are being
  let go of (a destructor that registers).
- **A call that fails once its deadline has passed throws the deadline's
  exception.** A deadline is kept by more than one timer: the context's
  own in Go, a connection's, and PHP's for a handler that Go or Rust
  called. When one of the others failed a call a moment before the
  context's own timer, PHP got the call's error (a `Cairo\NativeException`
  for a native function whose handler was ended) where it now gets
  `Cairo\Context\DeadlineExceeded` whichever timer was first.
- **A fiber of the app's own writes into its handler's output buffers after
  it started a task.** A fiber that a handler makes itself (`new Fiber`)
  echoes into the buffers of the code that resumed it. In fiber mode that
  holds after the fiber called `Cairo\async()` too: the task runs with
  buffers of its own, and the handler's are PHP's again when the fiber goes
  on. A buffer that such a fiber leaves open ends with its request.
- **The report of a shared connection names the code that an object went
  in.** A listed extension's object can wait as it is freed (a connection
  that says goodbye), from wherever its last reference went. When another
  fiber of the thread waits on the same connection just then, the server
  writes its warning ("two fibers of a PHP thread wait on one connection")
  with the function of the app that let the object go, or `(no function)`
  for a file's own code, and with no extension, and the wait is refused
  with its exception, as one inside a function of the extension is.
- **Reading the umask sets nothing.** The umask is the process's, so every
  PHP thread has the same one, and the system has no call that only reads
  it. `umask()` with no argument, and the mode that `move_uploaded_file()`
  gives the file it moved, now read it where the kernel tells it (the
  thread's status in `/proc`), so threads that read it at the same time
  leave the process with the umask it had. `umask()` with an argument is
  one call, which sets the umask and returns the one before, and PHP puts
  that one back when its request ends, as it always has.
- **A shutdown function of `cairo php` reads the script's globals after a
  fatal error.** A script's global variables are kept with the code that
  runs, and a fatal error ends that code where it is: the command now
  moves them into the table of globals first, whether the error was in the
  script, in a file it included or in the code of `-r`, so a shutdown
  function (a framework's report of the error) reads them as the script
  left them and the command ends with status 255, as under PHP.
- **Code that runs while a PHP request shuts down after a fatal error finds
  its thread in order.** A fatal error ends the PHP request of its thread,
  and code still runs until that request has ended: the close of a stream
  that the app kept open, an object's free handler (a connection's
  rollback), a session's save handler. The fibers that waited are gone by
  then, and the thread forgets what it kept of them as their stacks are
  freed, before any of that code runs: the fibers that were parked and
  their timers, the waits on persistent streams, the persistent connections
  that were being made, the objects of a listed extension that waited as
  they were freed and the waits of its library, and what the requests kept
  of the thread's last errors. Such code does what it does to its end: a
  write to a persistent stream is one that nobody else is in, a context
  that is canceled and a channel that is sent to wake nobody, and a task
  begins with no last error of a request that is gone.
  A fatal error can end a wait itself too (the hard memory limit, where the
  wait asks for memory): PHP frees that fiber's stack at once and runs the
  app's shutdown functions next. The wait takes what it noted on the thread
  off before the error goes on, and a parked wait is written into the
  thread's tables only once nothing of it can fail any more, so a shutdown
  function that writes to the same persistent stream, closes a socket or
  makes a persistent connection does so to its end.
- **A list of a PHP thread says that it has room once it has the memory.**
  The lists that a thread keeps for its fibers and for the worlds of its
  apps (the fiber contexts it lets go of, the static properties and the
  classes that the worlds know, the objects they keep) grow as they fill,
  and each notes its new room once the allocation has returned. A fatal
  error at such an allocation (the hard memory limit) leaves the list as
  large as it says, so what still runs until the PHP request has ended (a
  shutdown function that loads a class, the end of the request's fibers)
  adds to it as before.
- **A value from Go that does not fit in a PHP thread's memory leaves
  nothing behind.** A long answer of a Go operation, and a message that a
  WebSocket's client sent, are copied into C memory first, and PHP makes
  its value from that copy. Where the value passed PHP's hard memory limit,
  the fatal error that ends the thread skipped the copy's release, so the
  process kept its size, outside every limit, each time. It is released
  before the error goes on.

- **A fatal error at a fiber switch is raised in the code that the switch
  goes to.** What a thread does as it switches between two fibers can fail
  where it takes memory at the hard memory limit: a world's values that
  move, a registered ini setting that gets a request's own value. Each such
  step runs in a try of its own, at whichever switch, and the error is
  raised at the next safe point of the code switched to, when PHP has
  finished the switch and its notes of the fiber that runs are true. A
  shutdown function of the app then runs outside every fiber, as after any
  other fatal error, also where it closes a socket that another request
  waits on. The context of a fiber that PHP destroys while the fiber is
  still bound to it waits for its release on a list that takes no memory,
  so that step cannot fail. A switch that moves no world and changes no
  setting does not enter the try.
- **An interrupt stops a server that started with it ignored.** A shell
  starts a background job with SIGINT ignored, and the server takes the
  signal back when it begins to listen for the signals that stop it. The
  handler stays the one that listens, however many PHP requests have
  started since (a thread that was replaced, every request in classic
  mode), and every signal handler of a server asks for the signal stack: a
  server's PHP threads install no handler of PHP's signal layer, as opcache
  has it around its preloading, and PHP looks for none as a request ends
  (`zend.signal_check`). `cairo php` keeps that layer, for a script's own
  handlers (`pcntl_signal()`).
- **`sleep()`, `usleep()` and `time_nanosleep()` suspend the fiber whatever
  type their time has.** In a file that declares no strict types PHP
  converts a whole float, a numeric string, a bool and null to the integer
  these functions take: such a call suspends its fiber for the sleep, and in
  classic mode ends at the request's deadline, as a call with an integer
  does. The arguments are read by PHP's own rules, in the mode of the
  calling file, so a file that declares strict types gets PHP's `TypeError`,
  and what PHP says of a conversion (a fraction that is lost, a null) is
  said once.
- **`move_uploaded_file()`, `is_uploaded_file()`, `gethostbyname()` and
  `gethostbynamel()` take what PHP converts to a string.** In a file that
  declares no strict types PHP converts a number and an object with
  `__toString()` to the string these functions take: such a path names the
  request's upload or the place to move it to (Symfony's and Laravel's
  `UploadedFile::move()` name that place with an object), and such a host
  name is looked up while only its fiber waits. The arguments are read by
  PHP's own rules, in the mode of the calling file, so a call that PHP
  refuses gets PHP's own error: an argument too many, a NUL byte in a path,
  an object in a file that declares strict types, and PHP's warning for a
  host name of more than 255 characters.
- **The code of a declared app works in the directory its server was
  started in.** `getcwd()` is that directory on every thread and in every
  mode: where `server.php` runs, in a request, in a task of it and in an
  offload job. A relative name is the app's there: a file is read and
  written in that directory, and a relative `require` finds the app's
  file, whatever its name. PHP makes the directory of a script it runs
  the working directory, and the file that each PHP thread runs first is
  one of Cairo's own: it is run as no script, so the directory stays the
  process's. A script of classic mode (`scripts()`, or a folder that is
  served with no declaration) works in its own directory, as under
  PHP-FPM. Its shutdown functions run in that directory too, also after
  the script went elsewhere.
- **A server runs an app whose `open_basedir` lists the app's folders
  alone.** Cairo's own PHP files are in a directory that the engine makes
  as it starts, and PHP loads them from there whatever the setting says:
  as the server and `cairo php` start, and a class of Cairo's that is
  loaded on its first use, also after the app tightened the setting
  itself with `ini_set()`. The setting is as the admin wrote it, and it
  holds the app's code as before: PHP's file functions refuse it a file
  outside the setting, one of Cairo's own included. The system's
  temporary directory need not be listed for the server.
- **An app moves an upload that the server keeps outside `open_basedir`.**
  `move_uploaded_file()` and `UploadedFile::moveTo()` move an upload that
  Go read by the steps of PHP's own function: the place the file goes to
  is checked against the setting and the upload is not, so the setting
  need not list `upload_tmp_dir` or the system's temporary directory. What
  is moved is a file that the server wrote for an upload of the request
  that asks. A move that cannot be made says why with PHP's own warning
  (`Unable to move`), where `move_uploaded_file()` only returned false.
  `$file->contents()` reads the upload with PHP's file functions, under
  the setting, as before: move the upload first, or keep the uploads in a
  folder that the setting lists.
- **`cairo serve`, `cairo php` and `cairo.yml`.**
  - A SIGTERM that comes while a server is starting anew (`--watch`) stops
    it. The new process never heard of it and served on.
  - `--watch` takes a file that changed and changed back within 100 ms for
    one that did not change. The server crashed.
  - `cairo php -l` of a file that is not there ends with status 1, as
    PHP's command line does, and not 255.
  - The admin API's socket is removed as the server stops taking its
    clients and not once more when the last one has left, which could
    remove the socket of the server that had taken its place.
  - In `cairo.yml`, a default can hold a name of its own
    (`${LISTEN:-${HOST:-0.0.0.0}:8000}`): the value kept a `}` too many. A
    second document (after `---`) is an error with its line, where its
    settings were passed over without a word, and so is a `sample` of
    `.nan`.
- **The last bytes of a `tls://` stream are sent before the process ends.**
  A script of `cairo php`, or a server that stops, that wrote to a TLS
  stream and closed it could end before Go had sent all of it: 2 MB to a
  peer that reads slowly arrived cut off, with no error. The process now
  waits for the streams that PHP closed, for 30 s at most.
- **Work after an answer ends with its PHP thread.** What code waits for in
  Go after the answer, or under `withoutCancel()` (a channel or a lock that
  the threads share), had nothing that ended it when the thread died:
  a `recv()` that nobody was left to hear took the channel's next message,
  which was then lost.
- **A pool's place goes to whoever waited the longest.** When a connection
  of a `Cairo\Pool` was dropped, the longest waiting fiber was woken for its
  place, and another that asked before it ran took it: the first waited
  again, now behind all the others, up to its `acquireTimeout`.
- **A PHP thread that runs out of memory as it makes the first object of a
  listed extension's class keeps no lock.** Every other thread that made one
  of that class waited for it for ever.
- **`$app->detectLeaks()` on an app with a class that cannot be used.** A
  static property whose value names a class or a constant that the app does
  not have (of a package that is not installed) threw into the server after
  the request, which ended the PHP thread. The detector leaves such a
  property out.
- **Smaller ones.**
  - A server file whose path is not UTF-8 starts.
  - The requests that wait for a PHP thread in isolated and classic mode
    count in the metric `cairo_php_requests_in_flight` and in the admin
    API's `in_flight`, as in fiber mode.
  - A reload that meets an offload thread whose job ends it with a fatal
    error logs one thread that stopped unexpectedly, and not a second one.
  - The slow request log has the waits of `Cairo\Net` and of named channels
    and locks under `connect`, `socket` and `wait`, which were `other`.
  - A `Response` that a handler returns after it began to stream is not
    sent, as before; the log now says so.
  - A gRPC call whose PHP thread died ends with INTERNAL and "internal
    error", and the log has the rest.
  - `slowRequests()`, `heavyRoutes()`, `detectBlocking()` and `tracing()`
    refuse a number that is none (`NAN`, `INF`), and `maxMemory()` a size of
    more bytes than PHP can count, where they are called. The server failed
    later, with an error that did not name the setting.
  - On musl, `sendmsg()` and `recvmsg()` of an extension's library with
    unset padding in its message's header work, as with libc's own.
- **A folder's scripts have the time `php.ini` gives them under
  `open_basedir` too.** A folder or a file that is served with no
  declaration ends a script at php.ini's `max_execution_time`. The server
  has that value from PHP's own reading of php.ini and of the directory it
  scans, kept under a name of the server's own before the setting is
  turned off for its threads: no file is read for it afterwards, so an
  `open_basedir` that does not list php.ini's folder changes nothing, and
  the server logs no warning about the file as it starts. A value that
  php.ini gives inside a `[PATH=]` or `[HOST=]` section alone is no
  deadline: PHP applies such a section under CGI and FastCGI, and no other
  setting of one counts here.
- **A server starts whatever `disable_functions` says of the functions
  that read an ini file.** Cairo's PHP code calls no `parse_ini_file()`,
  `php_ini_loaded_file()` or `php_ini_scanned_files()` as a server starts,
  and asks C for php.ini's time limit: a php.ini that disables them, as
  the lists for a hardened php.ini do, serves a declared app and a folder
  of scripts, whose scripts keep php.ini's `max_execution_time`.
- **Cairo's own PHP code calls no function that a hardened `php.ini`
  disables.** `disable_functions` can list `chdir`, `chmod`, `umask`,
  `error_log`, `ini_set`, `ini_restore` and `ini_alter` beside the
  functions that run commands, as guides for a hardened php.ini do: a
  declared app in every mode, a folder of scripts, a reload, an offload
  job and a script of `cairo php` work under it. What the server needs
  of such a function is done in C, by a function that does that one
  thing: a script beside an app's routes runs in its own directory (by
  the steps of `chdir()`: where `open_basedir` allows the directory, and
  a relative name is looked at anew there), a moved upload has the mode
  of a file the app made (the umask is read from the kernel, on Linux 4.7
  and newer, and no longer set for a moment to read it), what
  the server writes to PHP's log is written (an exception that no handler
  caught, a cleanup that failed, a transaction it rolled back, a blocking
  report), a thread that a reload started has opcache compare its files
  with the disk, a script of `cairo php` has a stack as large as its
  thread's, an offload job begins with the thread's default locale, and
  Datadog's tracer has the settings it needs where one PHP request serves
  a thread's requests. None of those functions sets a setting or calls a
  function that its caller names. `$file->moveTo()` is
  `move_uploaded_file()`, the app's own call, and needs that one
  enabled. A test has the names that such lists give and fails when a
  PHP file of the runtime calls one.
- **The files that `Cairo\Net\listen()` and `Cairo\Grpc\Client` name are
  read as PHP reads them**, as a TLS client's are. A relative name is one
  from the working directory of the code, as it starts the listener or
  makes the client (a classic script's own folder, wherever `chdir()`
  went), not from the directory the server was started in. The `cert` and
  `key` of both and the `.proto` files that a client names are read from
  inside `open_basedir` alone; a `cafile` is not held to it, as in a
  stream's options, and what a `.proto` file imports is read from its own
  directory, as before. For a name outside it
  `Cairo\Net\listen()` throws a `NetException`, and each call and stream of
  the client the `ClientException` of a file that cannot be read (INTERNAL
  for a `.proto` file, UNAVAILABLE for a TLS file).
- **How a PHP thread serves its requests is settled before its first one.**
  Whether a classic thread's requests are PHP's own SAPI requests, that its
  declaration has been checked, that a reload started it (opcache then
  compares its files with the disk), that its requests share it (each fiber
  then has its own output buffers, and `session_start()` throws), which
  extensions' functions suspend only their fiber, and where `putenv()`
  writes: Cairo's PHP code says each as the thread starts. The internal
  functions it says them with change nothing for the requests that come
  after the one that calls them, and where Cairo's own PHP files are is no
  longer said from PHP at all (the internal function
  `cairo_plain_runtime()` is gone): the server knows the directory it wrote
  them to.
- **A classic script's directory is entered as `chdir()` enters it.** What
  runs a script beside an app's routes makes the script's directory the
  working directory where `open_basedir` allows it, and by no other way,
  whoever asks for the script: under a setting of `.` a script that the
  server chose runs in its own directory, and code that runs another one
  does so under the setting as it is for that code. A script that the
  setting allows in a directory that it does not allow runs in the
  directory the code is in, as an included file does, and PHP says nothing
  of the directory.
- **A TLS client's file names are read as PHP reads them.** The `ssl`
  options of a stream (`tls://` and its kin, and
  `stream_socket_enable_crypto()`) and the options of
  `Cairo\Net\dial('tls', ...)` name files that Go reads for the
  handshake: `cafile`, `capath`, `local_cert` and `local_pk`. A relative
  name is read from the working directory of the code that connects,
  which is a classic script's own folder and wherever `chdir()` went, and
  `local_cert` and `local_pk` are read from inside `open_basedir` alone,
  by ext/openssl's own steps: a name outside it fails the connection, with
  PHP's warning for a stream and a `NetException` from
  `Cairo\Net\dial()`. The key is read only beside a certificate, as PHP
  reads it, php.ini's `openssl.cafile` and `openssl.capath` are read by
  the same rule, and an option of `Cairo\Net\dial()` that names a file
  is a string. In every mode and in a script of `cairo php`.
- **A `tls://` stream is connected by Go whichever connect it was opened
  with.** `stream_socket_client()` returns a `tls://`, `ssl://` or
  `tlsv1.x://` stream once Go has connected it, checked the server's
  certificate and finished the handshake, with
  `STREAM_CLIENT_ASYNC_CONNECT` among its flags too, as ext/openssl
  handshakes before the call returns with that flag, and on a persistent
  stream as well. PHP's own connect is a plain socket's alone (`tcp://`,
  `unix://`), where that flag waits for nothing as before; a TLS stream
  that Go cannot connect has failed its connect.
- **`getenv()`, `gethostbyname()` and `gethostbynamel()` return a value
  that only their caller holds**, as PHP's own do: a string of its own for
  a name that `putenv()` set and for a script's CGI variable, and a name
  and a list of its own from a lookup that a fiber made. PHP's optimizer
  has these functions down as returning a new value, and the code its JIT
  compiles counts on that.
- **A stream's timeout that no clock counts to is no timeout.** In a
  classic request that has a deadline, a read or a write of a stream whose
  own timeout is longer than 292 years
  (`stream_set_timeout($stream, PHP_INT_MAX)`, which is how code says
  "never") waits for its peer, where it ended at once as timed out.
- **`json_last_error()` tells of the app's own last call.** What Cairo
  itself writes and reads as JSON leaves it as it was: an object that
  crosses to Go (an argument of a native function is sent as JSON text), a
  value that Go answered as JSON, and what the thread asks Go for a
  stream's TLS where no fiber waits for it (a `tls://` connect and
  `stream_socket_enable_crypto()` in a script of `cairo php`, the latter in
  a classic request too). Each of them reset the error of a `json_decode()`
  before it, and one that failed left an error of its own.
- **A TLS connect reads the options its context had when it began.**
  Reading the `ssl` options of a stream's context can run code of the app:
  an option that is an object where a number is read warns, and the app's
  error handler runs. The connect holds the options it began with while it
  reads them, and what such a handler writes to the same context is the
  next connect's.
- **An answer has the header values it began with.** A header's value that
  is an object is turned into a string by the app's `__toString()` while
  Cairo writes the answer's headers for Go. The list of values is held
  while it is written, and what that code writes to the same list (one
  that the headers hold by reference) goes to a copy.
- **A host name, a path or a passphrase that is not UTF-8 reaches Go as it
  is.** What PHP's hooked functions ask Go for (a connect, TLS on and off, a
  lookup) crosses in Cairo's binary form, as every other Go operation's
  arguments do, where it was JSON text, which has no way to carry such a
  byte: inside a request, `stream_socket_client()` and `gethostbyname()`
  threw a `JsonException` for such a name where PHP returns `false` or the
  name, and a TLS option with such a byte (`passphrase`, `cafile`,
  `local_cert`, `peer_name`) failed a connect that plain PHP makes, in a
  script and in `stream_socket_enable_crypto()` of a classic request too.
  A request for TLS that carries no options is refused by Go.
- **A context's time that no clock counts to is no deadline.**
  `Context::withTimeout()` with thirty years or more (`INF`,
  `PHP_INT_MAX`, which is how code says "never") and `withDeadline()` with
  a date that far away derive a context that ends when the one it derives
  from does or when it is canceled, as one of `withCancel()` does, and
  `withoutCancel()` counts such a time as thirty years. A time of 292
  years or more did not fit the thread's clock, which counts nanoseconds:
  the context was past its deadline as it was made, and every wait under
  it threw `DeadlineExceeded`.
- **A timeout that no clock counts to is thirty years, whatever the CPU.**
  A time in seconds that server.php or a call gives Go counts as thirty
  years when it is that long or longer (`PHP_INT_MAX`, `1e10`, which is
  how code says "never"). Such a number did not fit Go's count of
  nanoseconds, and what it became was the CPU's choice, on amd64 a time
  already over: under `Middleware::timeout()` with such a time every
  request was answered 504, a route's `cache()` kept no answer, and a call
  of a gRPC client with such a `timeout` failed with its deadline. And a
  request whose own deadline is past the year 2262 (a gRPC client may give
  its call 292 years) has no deadline for PHP and for a Rust function that
  waits, where nanoseconds since 1970 tell none; Go still ends the call at
  it.
- **`Cairo\sleep()` on a thread sleeps the time it is given.** Where no
  fiber runs it (server.php's own code as the server starts, an
  `offload()` job, a script of `cairo php` with `CAIRO_SCHEDULER=off`) the
  thread itself sleeps, in whole seconds and the rest: thirty years for
  that long or longer and for `INF`, and not at all for a negative time or
  `NAN`, as in a fiber. It slept through `usleep()`, which counts
  microseconds in 32 bits: a sleep of more than 71 minutes returned after
  what was left over of that count before PHP 8.6 (`Cairo\sleep(4295)`
  after 33 ms) and threw a `ValueError` on PHP 8.6, a negative time threw
  one, and `INF` returned at once.
- **A time that is `NAN` is no time on every PHP.** `Cairo\sleep()` with
  it returns, a `select()` that finds no case ready gives up, and
  `Context::withTimeout()` and `withDeadline()` derive a context that is
  past its deadline, as each does with zero and with a negative time, and
  `Cairo\Pool` refuses one for `$acquireTimeout`, `$maxLifetime` and
  `$maxIdleTime` as it refuses a negative time. Such a time was cut off
  with `max(0.0, ...)`, which is `0.0` for `NAN` on PHP 8.3 and `NAN` from
  PHP 8.4 on: there the sleep and the `select()` waited until their
  context ended, and the derived context's deadline was `NAN`. A pool took
  it for no limit.
- **A thread that a library started by itself gets curl's own functions.**
  The binary defines `curl_easy_perform()` and `curl_multi_wait()`, so that
  a transfer inside a request suspends only its fiber. A call of either
  from a thread that is no PHP thread, one that an extension or a library
  started to send in the background (a tracer's sender, a reporter of
  errors or metrics), is libcurl's own function, as a call outside a fiber
  is; a PHP thread's calls are as they were.
- **An answer's header that is named by a number has that number as its
  name, with its sign.** PHP keeps a name that is a whole number as an
  integer key of an array (`['-1' => 'x']` of a `Response`, and
  `header('-1: x')` in isolated mode and in a classic app with a route
  beside its scripts), and the answer has the header `-1`. A negative one
  was written as an unsigned number: `-1` left as
  `18446744073709551615`.
- **A request's header that is named by a number reaches the app under
  that number.** A client may name a header by a whole number (`7: x`,
  `-1: x`), and PHP keeps such a name as an integer key of an array.
  `Request::header('7')` and `Request::form()`, the superglobals of
  isolated mode and of a classic route, the Symfony and PSR-7 adapters and
  a script that is served alone read that request as they read any other,
  and a script has the header as `$_SERVER['HTTP_7']` (`HTTP__1` for
  `-1`), as under PHP's own server.
- **`isset($_SERVER['HTTPS'])` is false for a plain HTTP request** in
  isolated mode and in the Symfony and PSR-7 adapters, as under PHP-FPM
  behind nginx: the key was there with an empty value, so code that asks
  with `isset()` made `https://` links. `PHP_AUTH_USER` and `PHP_AUTH_PW`
  (or `PHP_AUTH_DIGEST`) are there for a request that has credentials, and
  `SERVER_PORT` is the listener's: isolated mode had none of these.
- **`$_FILES` has every upload of a form with more than 166 file fields.**
  Cairo built the array through `parse_str()`, six values a file, and
  `max_input_vars` (1000) cut it: a later file had some of its keys or was
  missing.
- **Uploads follow PHP's rules in three more places.** A form's
  `MAX_FILE_SIZE` field limits the files after it (`UPLOAD_ERR_FORM_SIZE`),
  a file field that was left empty does not count toward
  `max_file_uploads`, so a file behind 20 such fields arrives, and the
  `type` of a file is the client's without its parameters (`text/plain`
  for `text/plain; charset=utf-8`) and empty for a file that was not kept.
- **`publicDir()` serves an `index.html` at its own path.** `/docs/index.html`
  was redirected to `/docs/`, which `publicDir()` leaves to the app, so the
  file could not be reached.
- **`PATH_INFO` keeps the slash at its end.** A script that was asked for as
  `/index.php/a/b/` got `/a/b`, and as `/index.php/` none at all; PHP-FPM
  behind nginx has `/a/b/` and `/`.
- **A stream, a WebSocket or an answer of topics that begins while the
  server stops no longer holds the stop.** Those there were as the stop
  began were ended, and one that a request in flight opened a moment later
  was not: the server waited its whole grace time for it. Such a stream has
  5 seconds, so that a short answer is still sent whole, and the others end
  at once.
- **A streamed answer keeps a header that Cairo set before it.**
  `X-Request-Id` of `Middleware::requestId()` was replaced by one that PHP
  named, where an answer in one piece has both, and a hint that named it
  (`earlyHints()`) took it away from the answer.
- **An upload that follows a client who left is read.** A folder's scripts,
  and a declared app whose every route is `scripts()`: when a client left
  while its script ran, the next request on that PHP thread was not served
  as the others are, and a form with files in it reached its script with
  empty `$_POST` and `$_FILES`.
- **An upload stays for code that runs on after its client left.** The files
  of a form were removed as soon as the client left or the deadline passed,
  also under code that went on: one that computes, or that runs under
  `withoutCancel()`, as every request of the Laravel runtime does. An
  `UploadedFile` then read as empty and could not be moved. They are removed
  once PHP is done with the request, as under PHP-FPM, also on a server that
  stops meanwhile.
- **A reload leaves no PHP thread behind.** In the same two kinds of app, a
  script that waited through Cairo (`Cairo\sleep()`, a task, a channel) while
  the code was reloaded kept its replaced thread, with the app's memory, for
  as long as the server ran.
- **A signal that comes just before a script sleeps reaches its handler.** In
  a script of `cairo php` under the scheduler, a signal that arrived in the
  moment before a `sleep()` or another wait of the thread could stay
  unhandled until that wait was over, a `sleep()` that a signal ended could
  be followed by the script's next statements before the handler, and a
  handler could run twice for one signal: together about 1 of 100 signals
  sent at that moment. A worker's SIGTERM could so be seen a whole sleep
  late.

## [0.20.0] - 2026-12-24

A release about what a request costs. The static musl binary allocates
with mimalloc and its PHP is compiled with a profile of what requests run,
`cairo serve` runs its threads under Linux's batch policy, a
`Cairo\Channel` hands a value over in half the time and `Cairo\Net` costs
less for each connection and byte. PostgreSQL can keep a connection's
statements prepared (`'cairo.keep_statements' => true`), and
`$app->maxRunning()` lets an app in isolated mode have many threads with a
few of them running. The JIT's default on PHP 8.4 and newer is `1054`,
because PHP's tracing JIT could hand a `catch` an old value of a local
(php-src#24445), and a server no longer freezes for a minute as it starts.

### Added

- **PostgreSQL keeps a connection's statements prepared when the
  connection asks for it.** Cairo runs a PDO pgsql statement in one round
  trip, and the server parsed and planned the same SQL again for every
  request. A connection made with the option `'cairo.keep_statements' =>
  true` has the server prepare a statement at its fifth use and runs it by
  name from then on, still in one round trip, as the drivers of other
  languages do: the app's code and its PDO statements are as they were. Off
  unless the option is there, because it asks something of what stands
  between the app and the server: a pooler that hands one server session to
  several clients must know prepared statements (PgBouncer from 1.21 with
  `max_prepared_statements`). A statement is run by its kept name only
  outside a transaction, where a statement that the server no longer has,
  or whose result has other columns after a migration, is run again as it
  came and its caller sees nothing of it; a connection keeps 256
  statements. Measured on one CPU beside its database, 16 connections: a
  page of two lookups by key answered 4,600 to 5,400 requests a second and
  6,700 to 9,400 with the option, a page of one join 4,200 to 4,400 and
  7,200 to 8,200.

- **`$app->maxRunning()`: many threads in isolated mode, a few of them
  running at a time.** A thread of isolated mode has one request, so an app
  whose requests wait wants many threads, and then every thread computes at
  once when the requests do not wait: the system shares the CPUs among them
  in turns and the slowest requests get slower. With `maxRunning(threads: 4)`
  (`limits.max_running` in `cairo.yml`; off by default) a request begins
  only while fewer than that many threads run one, and a thread that waits with
  its request (a database, an HTTP call, a sleep) gives its place to a
  request that waits for one. Measured on 2 CPUs with 100 threads and 200
  connections: a page that only computes was answered 27,400 times a second
  and 36,000 to 39,000 with two running, its 99th percentile 74 ms and
  17; a fast page beside 50 requests that sleep had a 99th percentile of 36
  ms and has 10; requests that only wait were answered as often. It is for
  apps whose requests mostly compute: a page that waits 10 ms and computes
  for half a millisecond was answered 12 to 16% less often at full load,
  because each request then begins on a thread that has to be woken.
- The parameter of `$app->maxInFlight()` is named for what it counts,
  `maxInFlight(requests: 500)`, as `maxRunning(threads: 4)` is. A call that
  named it `n:` names it `requests:` now; a call by position is as it was.

### Changed

- The README opens with what Cairo is for, a short demo and one command to
  try it. New for contributors: `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, a
  pull request template and issue forms, one of them for reporting how an
  app ran on Cairo.
- **The static musl binary allocates with mimalloc.** Every `malloc()` and
  `free()` of the binary (PHP's own memory comes from its allocator as
  before; the rest is the libraries', Go's calls into C and Cairo's
  messages between threads) is mimalloc's (v3.7.2, hardened: guard pages,
  encoded free lists, a check of each free), linked in the place of musl's,
  which takes one lock for all threads and maps and unmaps each block of a
  few KiB. Cairo gives the memory that threads freed back to the system
  (`mi_collect()` where a PHP thread has ended and every 10 s), which
  mimalloc does not do by itself. Measured side by side against the same
  build with musl's: 16% less CPU for an answer of 16 KiB, 18% for one of
  100 KiB, 38% for one of 1 MiB, 20% for a POST of 100 KiB, 4.6% for a
  Symfony page with a query, 3.1 to 3.7% for a plain PHP page with a MySQL
  or PostgreSQL query, 3.5% for a plain hello, 1.8% for a page that makes a
  curl request, a Laravel and a Symfony hello the same, for 3 to 4 MB more
  memory a server with 2 PHP threads, 8 MB with 8 and 14 to 20 MB with 16.
  The glibc binary keeps glibc's allocator.

- **A time slice ends in a loop that the JIT compiled in pieces.** PHP
  takes the end of a slice at a jump, as a function begins and after a
  call, and code that the JIT compiled as traces which hand over to one
  another (a loop that calls methods which were compiled before it) has
  one such place left: where a function of PHP's own returns. No fiber gave
  way there, so a request in such a loop kept its thread until the loop was
  done, and every request that had begun on that thread waited for it. A
  fiber now gives way there too (from PHP 8.4, where PHP takes the
  interrupt before the function's frame is gone, and not where another call
  follows at once, as `json_last_error()` follows `json_decode()`). Beside
  one request after another of half a second in such a loop, a light page
  on the same two threads had a 99th percentile of 1.0 to 1.4 s and has 9
  ms, and was answered 11,000 to 12,000 times in 6 s where it was 73 to
  5,000 times; beside requests that gave way before, it measured the same.

- **`Cairo\Net` costs less for each connection and each byte.** A
  connection was given 64 KiB to read ahead into, which is 14 µs to
  allocate and wipe, and most connections are made for one exchange: it
  has 4 KiB now, and a read of more goes straight into its own memory, as
  before. What a connection or a datagram socket writes and reads crossed
  between PHP and Go as base64 text and crosses as the bytes it is. The
  API is unchanged. Measured as CPU for a request that dials, writes and
  reads once: 371 µs to 310 for a line of 20 bytes, 379 to 303 for 4 KiB
  each way, 2.6 ms to 1.3 for 256 KiB each way.

- **A `Cairo\Channel` hands a value over in about half the time.** What a
  channel holds and who waits on it is kept in C now, and `send()` and
  `recv()` are C: a value that is there, or a fiber that waits for one,
  costs no PHP call. The API and what `select()`, `close()`, `foreach` and
  a context's `done()` do are unchanged. Measured on one thread: a send and
  a receive on a channel with room 49 ns to 21, a round trip between two
  fibers 1,530 ns to 790, a sender that waits for its receiver 920 to 440,
  and a round trip through `select()` 3,080 to 2,740. A channel can no
  longer be cloned or serialized: a copy shared nothing with the fibers
  that waited on the original.

- **A release's PHP is compiled for what a request runs.** The static
  binaries, the images made of them and the builder images have a PHP that
  gcc compiled with the counts of a training run (profile-guided
  optimization), so PHP's own code is laid out for the paths a request
  takes. The training is pages of Cairo's own (a small app with a router,
  templates, a model on SQLite, JSON and a validator, and the classic
  example), served inside the build with no network, and its counts are
  pinned by their digest for each PHP, libc and architecture
  (`scripts/pgo-profiles`): a release is built from an input that was
  reviewed, and with the same profile it is the same binary again. A build
  stops on a profile of another compiler or another PHP and at a function
  whose code changed since it was counted, and a release stops unless
  every binary has a profile that the repository's own workflow made on
  main. `cairo version` has a line for it, `PHP profile:`, after the
  version, which stays its first line. Measured as CPU for a request, PHP 8.6 against the same build
  without a profile: on musl 1.5 to 3.0% less for a Laravel page, 1.8 to
  3.2% for a Symfony page and 1.1 to 2.0% for a plain PHP page; on glibc
  4.2 to 5.3%, 3.0 to 4.9% and 2.1 to 2.8%. A binary of `make static` has
  no profile unless the build names one (`PGO_PROFILE`), and an app's
  binary from the builder has the builder's PHP.

- **`cairo serve` runs its threads under Linux's batch policy.** A thread
  that wakes takes the CPU from the thread that runs there, and Go's
  threads wake about three times a request: on a server whose CPUs all run
  PHP, each wake pushed PHP off its CPU for a few microseconds of Go's
  work. Under the batch policy (`SCHED_BATCH`, which needs no privilege) a
  thread that wakes waits for a free CPU, or for the turn of the thread
  that runs to end, and Go takes what arrived meanwhile in one turn.
  Measured on a laptop, 2 PHP threads on 2 CPUs, 16 connections, the
  switch on against off in one binary: a plain page 10% more requests a
  second with its 99th percentile at 1.6 ms where it was 3.3, a Laravel
  page with a query 9% more, a Symfony page with a query 6% more, a plain
  page with a MySQL query 3% more, for 2 to 10% less CPU a request, and
  the same with the database on the server's own CPUs. What Go answers
  alone while every CPU runs PHP (a file, a cached answer, a native route)
  waits for that turn's end, a few milliseconds at most: a file beside a
  Laravel server at full load had a median of 0.43 ms where it had 0.13,
  and a light page beside requests that compute was answered 13% less
  often. In a container limited to one CPU, with 2 PHP threads, a plain
  page cost 9% less CPU a request and a Laravel page was unchanged.
  Measured on Linux 6.18 and 7.0, not on kernels before 6.6. A policy that
  the server was started with (`chrt`, a systemd unit's
  `CPUSchedulingPolicy`) is left as it is, a kernel or a sandbox that
  refuses has the server say so and run as before, as does a `/proc` that
  belongs to another pid namespace than the server's, and the programs an
  app starts inherit the policy (`chrt -o 0 program` starts one under the
  normal policy).
  `--sched-batch=false` or `CAIRO_SCHED_BATCH=off` turns it off.

### Fixed

- A server no longer freezes for a minute or two as it starts, which a
  binary built with Go 1.27 did on rare starts. Before Go 1.28 the runtime
  looks once at the threads that are in C when it stops the program (for a
  collection, or to set the number of its threads, which a server does as
  it starts), and can miss one: a thread that is on its way into C just
  then, or one that its monitor looks at in the same moment. The stop then
  waits for the monitor, which sleeps until the next timer of Go's, a
  minute with none. One timer is now always pending, so such a stop ends
  within about a second. Measured on builds whose runtime was slowed at
  either place for the test: a start froze for 121 s and for 60 s, and with
  the timer every one of 210 such starts answered, the slowest after 1.5 s.
  A running server could be held the same way when a thread of its went to
  rest at that moment, which a small program showed and no server did. An
  idle server wakes 6 more times a second for the timer (0.15 ms of CPU a
  second), and a build with Go 1.28 has none.
- A `catch` reads what the local variables of its function held when the
  exception was thrown, also in code that PHP's JIT compiled. With the
  server's default JIT on PHP 8.4 and newer, a `catch` could read an old
  value of an integer or float local, or find it unset, after a function of
  PHP's own threw in the same function (a flaw of PHP's tracing JIT,
  php/php-src#24445, in the binaries of PHP 8.5 and 8.6 and in a native
  build of 8.4). The default is now `opcache.jit = 1054` there: the tracing
  JIT without the locals it kept in CPU registers, which measured within 1%
  of the CPU of a plain, a Laravel and a Symfony page. A `php.ini` that
  sets `opcache.jit = tracing` itself keeps PHP's behaviour.
- A request of which something failed no longer ends its PHP thread when
  what it left behind is freed. Cairo has PHP collect the cycles such a
  request leaves once it is over, and what is freed then can wait (a
  statement that PostgreSQL prepared tells the server that it is gone) or
  throw (a destructor): the wait was refused, because the request's context
  had ended, and either way the thread ended with a fatal error, and the
  other requests it held failed with it. The collection now runs as cleanup
  does, with five seconds of its own (`withoutCancel()`), what it throws is
  logged, and in isolated mode it is over before the thread takes its next
  request.
- `DateTime::getLastErrors()` (and `date_get_last_errors()`) is each
  request's own in fiber and isolated mode, as the last error of PHP's
  other calls is since 0.19: a request whose time slice ended, or that
  waited, between parsing a date and asking for its errors could read those
  of another request's date.
- A binary whose PHP has no ext/libxml no longer crashes when a request's
  kept last errors are dropped.
- `install.sh` with a `gh` that cannot check an attestation (one from
  before `gh attestation verify --source-digest`, such as the 2.46 of
  Ubuntu's package) says that the check could not be made and installs by
  `SHA256SUMS`, as it does with no `gh`; `CAIRO_REQUIRE_ATTESTATION=1`
  still refuses.
- The builder removes the folder it made for a build when the build
  failed too. Started as root, as `docker run` starts it, `cairo-build`
  left that folder behind, with what the build had written there, and
  ended with `work: unbound variable` after the build's own error.
- A server whose binary has a Rust library no longer ends as it starts
  with `fatal runtime error: out of TLS keys`. A static binary has 128
  thread keys for the process, PHP 8.5 and newer take three of them for
  each PHP thread (an OpenSSL context of its own) until none is left, and
  Rust's standard library made the one it needs when a thread first needed
  it: with about 38 PHP threads or more, that was sometimes too late. The
  crate takes the key as the library starts, so the fix is in a library
  that is built on this release's crate. The PHP threads that found no key
  share OpenSSL's default context, as every thread does on PHP 8.4.
- A PHP thread that ended left PHP's lists for turning numbers into text
  behind, about 300 bytes (PHP 8.4 to 8.6 free them only when the process
  ends, and at a thread's end from their next releases), so a server that
  replaces its threads, as `maxRequests()` has it do, grew for as long as
  it ran: a Laravel app by about 0.6 MB for every million requests. The
  thread frees them as it ends.

## [0.19.0] - 2026-12-22

The builder image compiles PHP extensions into an app's static binary:
those that `cairo.yml`'s `build:` names and `cairo.lock` pins (one of
PHP's own, a PECL package, a PIE package or a folder of the app's), which
the cairo CLI's `cairo ext add` and `cairo build` drive. `cairo serve`
runs its code on huge pages, and a new world costs what its requests
change. The files and the images of a release carry GitHub's build
provenance, which `install.sh` and the CLI check, and a release is made
from a tag on `main` that only the repository's admins can push. The
binaries have PHP 8.3.38, 8.4.29, 8.5.14 and 8.6.1, php.net's security
releases. Much of the rest is what a security review of the runtime, the
builder and the release found, each closed with its test: the last error
of a call and what an offload job starts with are each request's own,
`cairo.yml` and the admin socket are taken only where they are the
user's, and the builder compiles an app's code as a user who cannot
change the image.

**Upgrading from 0.18.** Most apps change nothing. The glibc binaries
(`-gnu`) need glibc 2.38 or newer (Debian 13, Ubuntu 24.04, RHEL 10) and
no longer run on Debian 12: use the static binary or an image there.
`cairo serve` copies its code onto huge pages as it starts (9 to 12 MB
more RSS; `--huge-pages=false` leaves it, which a profiler needs).
`cairo serve` and `cairo admin` read their flags on either side of the
server file, where a flag after the file was dropped before. The binary
run as PHP reads only the `cairo.yml` that `CAIRO_CONFIG` names. A build
with `PECL_EXTENSIONS` names each package's SHA-256. `install.sh` and the
CLI refuse a release after 0.18.0 that shows no attestation. Update the
stubs package to `^0.19`, and the tags of the image and of the builder
image to `0.19`. The cairo CLI is 0.2.0; a Laravel app updates
`cairophp/laravel` to 0.5.1, an app on Octane `cairophp/laravel-octane`
to 0.6.1, and a Symfony app `cairophp/symfony-runtime` to 0.3.1.

### Added

- `compress(skipPrivate: true)` (cairo.yml `compress: {skip_private: true}`):
  an answer with `Cache-Control: private` or `no-store` to a request that
  has a cookie or an `Authorization` header leaves uncompressed, so a
  signed-in user's pages do not leak a secret through their compressed size
  (BREACH). Off by default.
- The assets of a release have GitHub's build provenance attestations:
  `gh attestation verify cairo-linux-amd64 --repo cairophp/cairo` says which
  workflow run and commit built a file. The release carries them as
  `attestation.sigstore.json`, and the images (`ghcr.io/cairophp/cairo`,
  `cairo-builder`) have theirs beside them in the registry.
- `install.sh` checks the downloads against the release's attestation where
  GitHub's CLI (`gh`) is installed and signed in: made by the release
  workflow at the commit of the release's tag, and it refuses what that does
  not vouch for. Every release after 0.18.0 has an attestation, so one that
  shows none is refused with or without `gh`. Without `gh` the script says
  that it goes by `SHA256SUMS` alone. `CAIRO_REQUIRE_ATTESTATION=1` installs
  nothing that was not checked (a release from before attestations, or no
  `gh`), and `=0` also installs a release whose attestation is missing.
- The builder image (`ghcr.io/cairophp/cairo-builder`) compiles PHP
  extensions into the static binary: `cairo-build --extensions LOCK` builds
  the `extensions` of an app's `cairo.lock` on the PHP and libraries of the
  image, so a build compiles the extensions and links, where a build of
  `Dockerfile.static` with other extensions builds PHP and the Go packages
  again. An extension is one of PHP's own that the
  release leaves out, a PECL package pinned by the SHA-256 of its archive,
  a PIE package (Packagist's type `php-ext`) pinned by its commit and the
  hash of its files, or a folder of the app's; each source is checked
  against its pin before it is unpacked, and nothing of PIE's own program
  runs. A Zend extension, a PIE package that is not thread-safe or not for
  Linux, an extension the binary has, and one that defines a name the
  binary defines are refused, and the binary is run with its extensions
  before it is kept. `cairo version` names each extension with what pinned
  it. `cairo-build fetch` does what needs the network first, so that the
  build after it needs none, and `--strict` also stops on Packagist's
  advisories of a PIE package. An app's build runs as the image's user
  `builder`, who cannot change its libraries and PHP, or put others in
  their place: the directory that holds both stays root's, and the user
  only makes its own files there.
- `cairo.yml`'s `build:` names what the builder compiles in:
  `build.pie` (a PIE package, with a version constraint and configure
  options), `build.folders` (an extension in a folder of the app's) and
  `build.apk` (the Alpine packages of the static libraries they need).
  They are checked with the rules of `cairo.lock`'s entries, and so are
  `build.extensions` (a name is a letter, then letters, digits and `_`)
  and `build.pecl` (a name, or name-version).
- The native image (`-trixie`) has `cairo-ext sources`, which fetches the
  pinned sources of an app's `cairo.lock` and checks each as the builder
  does, and leaves it where the image's `docker-php-ext-install` builds an
  extension: the cairo CLI's Debian build (`cairo build --debian`) builds
  the same sources as the static one.
- The skills tell agents of the CLI's `cairo ext add --pie` and
  `--folder`, `cairo ext update` and `check`, `cairo build --debian` and
  `--strict` and `cairo docker --scratch`, and to show a person the
  repository and commit of a new PIE package before its pin is committed.

### Changed

- **`cairo serve` runs its code on huge pages.** Before Go starts, the
  server copies the code that requests run (Go's, Cairo's and PHP's, in the
  binary or in `libphp.so`) into memory that the kernel puts on pages of
  2 MiB, and the copy takes the code's place: the CPU caches the addresses
  of a few hundred pages of code, a request runs through more than that of
  4 KiB each, and on huge pages a Laravel, a Symfony and a plain PHP page
  measured 1.3 to 3.6% less CPU (2.4 to 3.6% on Laravel and Symfony). Each
  server has the code in its own memory then (28 MiB of the static binary;
  its RSS grew by 9 to 12 MB) and starts in the same time.
  `--huge-pages=false` and `CAIRO_HUGE_PAGES=off` leave it in its files, and
  `cairo php` always does, as does a server whose kernel maps a file's code
  on huge pages by itself (a file just written, on a file system and a
  kernel that cache it in pages that large). A profiler such as `perf` finds
  no symbols for the code that moved: profile a server with
  `--huge-pages=false`. Where the move fails, the server says so and runs
  the code as it was.

- **A new world costs what its requests change.** A world that does not run
  keeps only the values of the static properties that are not the declared
  ones, each with its slot, where it kept every one: a booted Laravel app
  has 1,851 of them and changes a few dozen in a request, and each new
  world copied all of them in and freed all of them again. A switch
  between two worlds still looks at every slot.

- `Cairo\Native::call()` takes one or two arguments, as its signature says:
  a third throws `ArgumentCountError`, as for every internal function.
- `PECL_EXTENSIONS` of `Dockerfile.static` and `scripts/build-static.sh`
  takes each package as `name-version=sha256`, the SHA-256 of its archive
  on pecl.php.net, and the build stops on a package with no sum or another
  one. PHP's own source is checked the same way, against
  `scripts/php-sha256`; a PHP version that is not listed there needs
  `PHP_SHA256`.
- PHP's source comes from php.net's archive of the release, the file
  whose SHA-256 php.net lists, instead of the archive GitHub makes of a tag
  when it is asked for, whose bytes GitHub does not promise to keep.
- `Dockerfile.static` and `Dockerfile.gnu` build the C libraries in a step
  of their own (`STAGE=libs` of `scripts/build-static.sh`), ahead of
  `APK_PACKAGES`, `PECL_EXTENSIONS` and `EXTRA_EXTENSIONS`: a build with
  other extensions builds PHP again and finds ICU, curl, libpq and libzip
  in Docker's cache.
- **The glibc binaries (`-gnu`) are built on Debian 13** (they were built on
  Debian 12) and need glibc 2.38 or newer, where it was 2.36: Debian 13,
  Ubuntu 24.04, RHEL 10 and the distributions of their time. They no longer
  run on Debian 12: use the static binary or an image there. The static
  binaries and the images are as they were.
- The static binaries have ICU 79.1 (from 74.2), with its newer locale
  data: a date, a number or a sort order of ext/intl can differ where
  Unicode's data changed. They have libpq 19.0 (from 18.7) and libzip
  1.12.1 (from 1.11.4). The image and the static build are on Alpine 3.25
  (from 3.24), and the builder images with Rust have Rust 1.100.1 (from
  1.97.0).
- The Go modules are their newest releases, among them
  `github.com/coder/websocket` 1.8.17, `github.com/dunglas/mercure` 1.1.9,
  `github.com/klauspost/compress` 1.21.0 and `golang.org/x/crypto` 0.62.0.
- CI tests against MariaDB 13.1, PostgreSQL 19 and Redis 8.12 (11.4, 16 and
  7.4 before).

### Fixed

- The builder started as root (`docker run` of the image, as its header
  shows) reads the binary, and a glibc build's kit, with the rights of the
  user `builder` that built them, into a folder of root's alone, and
  `install` writes them where -o says: a link that the build left at the
  binary's name reaches nothing that `builder` cannot read, and such a
  build writes nothing to -o and fails. The build's folder is removed as
  `builder` too. -o a directory gets the binary as `cairo` and a glibc
  build's kit beside it.
- `admin.socket` in cairo.yml and `--admin-socket` take `off`, `no`,
  `false` and `0` in any case for no admin API (`config.Off`), as
  `CAIRO_HUGE_PAGES` does: `Off`, `OFF` or `0` make no socket of that
  name.
- A native function's argument that PHP refuses (a `TypeError`) is no
  longer read before the error is thrown: a bool, integer or float
  argument starts with a value of its own.
- The last error of a call is each request's own for more of PHP's readers
  too, in fiber and isolated mode and from one offload job to the next:
  `libxml_get_last_error()` where it reads libxml2's own error (PHP 8.3,
  and later PHP with internal errors off), `intl_get_error_code()` and
  `intl_get_error_message()`, `mysqli_connect_errno()` and
  `mysqli_connect_error()`, `socket_last_error()` with no socket, and
  `posix_get_last_error()`.
- An offload job begins with what a request begins with: the output
  buffers, the values of the `RequestLocal` statics and the default locale
  of ext/intl that the offload thread had before its first job, and no
  seed of `mt_srand()`. A job no longer finds an output buffer, a
  registered static's value, a locale or a seed that a job before it left.
- An offload job begins with no last error of a call (`error_get_last()`,
  `json_last_error()`, `preg_last_error()`, libxml's and openssl's): an
  offload thread runs the jobs of every request, and a job no longer reads
  what server.php or the job before it left on the thread.
- A PHP that a script of `cairo php` starts (`PHP_BINARY`), or a
  `cairo serve` it starts, reads the cairo.yml that `cairo php` or
  `cairo admin` found in the current directory with the same checks as
  they do: the file must still be the user's or root's, and a file, when
  it is read again. A file that is named in `CAIRO_CONFIG` is read as
  before. The runtime marks a found file in `CAIRO_CONFIG_FOUND`, for that
  path alone.
- The builder (`cairo-build`, scripts/cairo-ext) looks a PIE package's
  security advisories up by the tagged versions that Packagist has for its
  pinned commit, and says when the version that cairo.lock names is another
  commit's. A pinned commit that is no tagged version, or a version that
  cannot be read, makes every advisory of that package one that may apply
  (`--strict` builds nothing), and the other packages' advisories are listed
  as before. `phpext.AdvisoriesOf` does this for the cairo CLI as well.
- A fatal error or a native function inside a Fiber that server.php starts
  ends the start with PHP's fatal error, or answers, as it does on a request
  thread, in the glibc builds as in the static ones.
- `admin.socket: off` and `admin.socket: no` in cairo.yml mean no admin
  API, as `false` does, and so do `--admin-socket=off`, `false` and `no`.
- `CAIRO_HUGE_PAGES=0`, `false` and `no` (in any case) turn huge pages off,
  as `off` does, both where the code is moved before Go starts and for
  `--huge-pages`.
- On Linux the admin socket is made 0600 by setting the socket's mode before
  it is bound: the process's umask, which the PHP threads share, is left as
  it is.
- A world whose arrays cannot grow as it leaves (an allocation past
  memory_limit) puts back the values it had moved: the move is undone, not
  half done.
- `\cairo_request_over()` takes only the id of a request: 0 or less is a
  `ValueError`.
- In isolated mode the request a thread was given last is stored with its
  call, under the same lock, so a thread that ends never frees the slot of a
  request still to be served.
- The release images are built from binaries whose attestation says
  release.yml built them at the release's tag, not only from binaries that
  `SHA256SUMS` lists.
- The examples that echo request data say their Content-Type
  (`text/plain` or `application/json`).
- The last error of a call (`error_get_last()`, `json_last_error()`,
  `preg_last_error()`, libxml's errors, `openssl_error_string()`) is its
  request's in fiber and isolated mode: a request starts with none, and
  after a wait of any kind it reads its own, whatever the thread's other
  requests did meanwhile. Fibers of one request share it, as in PHP.
- Predis connects over TLS: the `ssl` option `crypto_type`, which Predis
  sets and PHP's ext/openssl does not know, has no effect, as under PHP.
  Where a stream's context names no `cafile` or `capath`, php.ini's
  `openssl.cafile` and `openssl.capath` name the authorities its TLS
  verifies with, as ext/openssl takes them.
- `Cairo\Pool::put()` inside a context of `run()` that has ended (its
  deadline, a cancel) drops the connection instead of giving it back, as
  `with()` does: a wait on it may have been cut off.
- The development image (`docker build .`) builds and starts again. It had
  not built since PHP was built with pdo_pgsql and the check of the copied
  layouts (no libpq, and the check's files were not in the build), it
  copied a folder of shared extensions that PHP 8.5 and newer do not have,
  and its runtime stage lacked three libraries that PHP links. A CI job
  now builds and starts it, each week and when its inputs change.

- `cairo serve` and `cairo admin` read their flags on either side of the
  server file (or the request): `cairo serve --threads 1 . --listen :8098`
  dropped `--listen` without a word, as it dropped every flag after the
  file when one stood before it, and served on the default address. A
  second file is an error that names both, and after `--` nothing is a
  flag.

- Where the kernel lets nobody replace the binary's code (sealed memory),
  `cairo serve` leaves the code where it is and says so, as for any other
  refusal: it took the refusal for code that was lost and ended with
  status 70. `--huge-pages` is read the same way by the code's move, which
  happens before the flags are read, and by the flags; where it cannot be
  (the switch as the value of another flag), the server's log says that
  it was read in two ways.

- A request thread of isolated or classic mode that ends after it answered
  (a fatal error or `exit()` in `Context::defer()` work, in what follows
  `fastcgi_finish_request()` or in an `afterRequest()` callback) gives its
  place among the request threads back: the thread that starts in its place
  takes the next request. The place was given back by the request's PHP
  alone, so each such end took one thread's worth of requests off the
  server until none was answered.

- A Rust route's request body counts twice against `maxBodies()` while its
  function runs, once for the server's copy and once for the function's
  own (`http::Request<Vec<u8>>`): the budget bounds both, and past it the
  client gets the usual 503 with `Retry-After`. It counts once while the
  call waits for a place, and the server lets go of its own bytes once the
  function's copy is made. A server with a Rust route does not start with a
  `maxBodies()` under twice `post_max_size`, where the largest body would
  be refused whenever it came; with no `post_max_size`, a body past half of
  `maxBodies()` is answered 413.

- Code under `withoutCancel()` has its request's context values in Go
  while the request runs, not its end: a Rust function that waits, called
  from such code inside a handler that a Rust function that waits called,
  is refused as `reentrant` at once, as it is from the handler itself.
  Its operations also see the request's other Go values (those of Go
  middleware) until the request has answered.

- A fatal error (`memory_limit`) while a request's state moves at a fiber
  switch, also on the way out of a task that has ended, ends that thread's
  PHP as a fatal error does anywhere else: the thread is replaced and the
  server goes on.

- `PDO::rollBack()` on a PostgreSQL connection where another fiber waits
  inside a query fails with PDO's error (by the connection's error mode)
  and leaves libpq alone: the transaction ends with the connection. This
  is what a request's end does with a transaction that its task's query
  shares. Also where pdo_pgsql is an extension that PHP loaded (the Debian
  image, the glibc binary with an extension built for it), where libpq
  comes with the extension.
- The binary's own `mmap()` checks its arguments as libc's does before the
  system call: a negative or unaligned offset, and a length past
  `PTRDIFF_MAX`, are refused.
- In isolated and classic mode a thread is given its next request once its
  request's PHP is over, with what runs after the answer (deferred work,
  `afterRequest()`, the code after `fastcgi_finish_request()`): a request
  that waits meanwhile stays in the queue, where `maxQueueWait()` and the
  other threads reach it.
- `Adapter::toSymfony()` sets `SERVER_PORT` to the port the server listens
  on, as a web server in front of PHP-FPM does, never to the port of the
  client's Host; the request event carries the listener's port (`port`).
- A transaction that a task of a request began, and is still in when its
  request ends, is the task's: the request's end leaves it to the task's
  end instead of rolling it back under the task.
- Classic mode with no declaration (C-served requests): a request whose
  client left while it waited in its thread's inbox is not run, as it is
  not in fiber mode.
- A thread's time-slice timer is deleted once the watcher has stopped,
  and the moved output buffers of a fiber are libc's memory, so a fiber
  switch never allocates against `memory_limit` for them. An isolated
  request taken from the queue is marked placed before its thread can
  answer it.
- Native functions: an argument whose struct embeds a pointer to a struct
  is filled through it, which is made where it is nil, as encoding/json
  does; `cairo.Call` returns a decoder's panic as its error. A `[N]byte`
  crosses as a string both ways, as its PHP type says. A value that did not
  fit is named by its kind, never shown, and JSON text that did not fit
  says only that. A value that holds itself (a pointer to an `any` that
  holds the pointer) ends at the depth limit, and a length of 4 GiB or
  more is refused.
- A plain object is packed for Go from its properties as `json_encode()`
  takes them, so PHP code that runs meanwhile changes a copy.
- `compress()` keeps at most 128 stream encoders open on a server; past
  that a stream or a body with no length leaves uncompressed. A handler
  that set `Content-Type` to nil (net/http's way to ask for no type) gets
  no sniffed type from the compressor.
- A native Go route that reads its body has the time a body has for PHP
  (60 s where the server has no read timeout), taken off once the body has
  ended. A Rust route gets the body the server read without another copy,
  and its request is built for the crate once it has a place.
- `cairo-build` is on the builder image's `PATH`, as a Dockerfile's
  `RUN cairo-build ...` has it.
- The admin client (`cairo admin`, and `admin.Dial` for the CLI) connects
  only to a socket of the user's in a directory that the user alone may
  use, the rule the server already followed (`admin.CheckDir`), and
  `cairo admin logs` writes control characters as text when its output is
  a terminal (`admin.Printable`). The server replaces only a socket at its
  path, and refuses a path that names another file.
- The binary run as PHP (the name `php` of the images, or PHP's own
  arguments) reads only the `cairo.yml` that `CAIRO_CONFIG` names, never
  the one in the current directory; `cairo php` and `cairo admin` read the
  one there when the user or root owns it, and a file that is read is
  named in `CAIRO_CONFIG` for the PHP the app starts (`PHP_BINARY`).
- `cairo.yml`: the values read are bounded, aliases included; an `ini:`
  value is written as a quoted php.ini string, so it is one setting
  whatever its characters (a number or a size, a boolean word and an
  expression of the `E_` constants stay bare, as php.ini reads them; a
  value from the environment is always quoted); and an error about a value
  from the environment names its `${NAME}`, not the value.
- A fiber keeps its turn on a persistent connection (`pfsockopen()`) from
  a read or a write until it waits elsewhere, also after a read that waited
  for its data: an answer read in pieces with work between them is the
  fiber's whole, and another request that uses the connection meanwhile
  gets the `RuntimeException` it gets while the fiber waits.
- A fiber that a time slice makes give way takes PHP's last error of a call
  along (`error_get_last()`, `json_last_error()`, `preg_last_error()`,
  `libxml_get_errors()`, `openssl_error_string()`), so the code reads its
  own after work of its own or a branch. Settings (`bcscale()`, the time
  zone) stay the thread's, as across a wait.

- A build checks the struct layouts that Cairo copied from PHP's
  extensions (libxml's and openssl's last errors, pdo_pgsql's connection)
  against the headers of the PHP it builds with, and stops where a field
  is elsewhere (`scripts/check-layouts.sh`, run by `scripts/build-php.sh`,
  `scripts/build-static.sh` and the native image's build). They were
  guarded by their size alone.

- Per-thread state is let go of where its use ends: the mark of a fatal
  error at a fiber switch at the end of a classic request, and the last
  errors that a fiber took along when it gave way, which were kept past a
  fatal error of another fiber and handed to other code by a fiber that
  was destroyed while it waited.

- `phpext.Unpack` bounds what an archive holds before it writes a file,
  and what it decompresses of one, so a crafted archive costs neither the
  disk nor minutes of CPU before it is refused.

- Version constraints are read as Composer reads them where a lower bound
  names a stability: `^1.2.3-beta2`, `~0.5.4-beta` and `1.2-beta - 2.3`
  took the versions before that stability too (`1.2.3-beta1`). The parser
  is now compared with composer/semver's answers for the versions and
  constraints of its own tests.

- A security advisory whose affected versions cannot be read no longer
  hides the others: it is reported by its id as one that may apply, beside
  those that do, and `--strict` stops on either.

### Security

- `cairo admin`, `cairo funcs`, `cairo skills` and every other command of
  Cairo's are its commands whatever files the current directory holds: the
  binary takes a first argument for a PHP script only when it names no
  command (the list is the one the commands are run from).
- `cairo php` and `cairo admin` read `cairo.yml` of the current directory
  when it is a file that the user or root owns, and a link to it that the
  user or root owns: the owner is read from the file that was opened, and
  those are the bytes that are parsed (`config.Read`). A FIFO or a device is
  refused without being read.
- An array that crosses to Go (a native function's arguments, an operation's)
  is held while it is packed: PHP code that runs meanwhile (a
  `JsonSerializable` inside it) and writes the array through a reference
  changes a copy of its own, and what crosses is the array as it was.
- `opcache.huge_code_pages` is off in `cairo serve` and `cairo php` whatever
  a php.ini, `cairo.yml` or `-d` says: Cairo moves its own code onto huge
  pages (`--huge-pages`).
- `install.sh` installs a release from before attestations (up to 0.18.0)
  only with the `SHA256SUMS` that its release published, whose SHA-256 the
  script carries, and refuses any other release that has no attestation. The
  kit of a glibc release is unpacked only when each of its members is a plain
  file or folder in `/opt/cairo/phpA.B`, with no owner of the archive's and
  its modes under a umask of 022, whatever the caller's umask is.
- The static build names the PHP version in its cgo flags, as `make build`
  does: Go's build cache keeps the cgo code of each PHP apart.
- `cairo-build` started as root (the image's own user) runs the build as the
  user `builder` and only writes the binary where `-o` says: an extension's
  configure and make and a Rust crate's build script run as `builder`.
- A release is made from a tag on a commit of `main` whose name is a version:
  the release workflow starts only from a tag push and checks both before it
  builds.
- The image workflow builds and pushes only at the release's tag: called by
  the release's run, or run by hand at the tag. Its static image is packed
  with the files of the tag, and only the jobs that push or attest have the
  permissions to.
- The binaries and the images have PHP 8.3.38, 8.4.29, 8.5.14 and 8.6.1
  (from 8.3.37, 8.4.28, 8.5.13 and 8.6.0), php.net's security releases of
  2026-12-17. Of what they fix, a Cairo server has: MySQL's string escaping,
  which the `gb18030` character set got around (CVE-2026-151070), and
  mysqlnd reading past a server's greeting and column packets
  (CVE-2026-151083); shell escaping that old character sets got around
  (CVE-2026-128988) and that could hang a request on a thread-safe PHP,
  which Cairo's is (CVE-2026-150185); temporary files that an aborted
  request left behind (CVE-2024-8928); a loop without end in
  `DateTimeZone::getTransitions()` (CVE-2026-150739); what the session
  files handler told of a path in strict mode (CVE-2026-150728); and two
  flaws in opcache's shared cache and its JIT (CVE-2026-150690,
  CVE-2026-150691).

- Time slices: the places where a fiber may be made to give way are read
  from PHP's internals and were checked against PHP 8.1 to 8.6. Slices stay
  on for every PHP; on a newer one, turn them off (`CAIRO_TIME_SLICE=0`,
  `--time-slice 0` or `App::timeSlice(0)`) until a release says that PHP was
  checked.

- Docker builds leave the checkout's `.git` and `.github` out of their
  context. Every workflow checks out with `persist-credentials: false`,
  `ci.yml` and `release.yml` grant `contents: read` and each job only what
  it needs, and the actions are pinned by commit, which Dependabot updates.

## [0.18.0] - 2026-12-17

The cairo CLI (cairophp/cli) is the command an app types, on Linux, macOS
and Windows: it installs the Cairo that the app's `cairo.yml` names and
runs it. That file holds an app's settings, and the App of `server.php`
starts from it; a running server answers an admin API on a Unix socket,
and a release carries the skills for coding agents as
`cairo-skills.tar.gz`. Native routes are HTTP routes that a Go or Rust
handler compiled into the binary answers with no PHP thread. In fiber mode
a request that has computed for 5 ms gives way to the other requests of its
thread, so one heavy request no longer holds the ones beside it. Datadog's
tracer gives each request, gRPC call and handler its own trace with nothing
to write, and an extension that writes its table of object handlers for
every object (phpredis) no longer ends the server.

**Upgrading from 0.17.** Most apps change nothing. In fiber mode another
request of the thread can now run between two waits: code that reads a
value the thread's requests share, computes and writes it back, and
counted on running alone until it waits, calls `Cairo\keepTurn()` first,
or the slices are turned off (`$app->timeSlice(0)`, `--time-slice 0`). The
images run `cairo serve`, which serves the `app.entry` of `cairo.yml` or
`server.php` as before. An app's library in Rust is built again with the
crate of this release (boundary 3). A span that an app opened itself for
each request for Datadog has to go. Update the stubs package to `^0.18`,
and the tags of the image and of the builder image to `0.18`. A Laravel
app takes `cairophp/laravel` `^0.5`, an app on Octane
`cairophp/laravel-octane` `^0.6`, and a Symfony app
`cairophp/symfony-runtime` `^0.3`.

### Added

- `cairo.yml`: the settings of an app in one file, next to its code. It
  names the Cairo and PHP versions the app runs on, its entry file, the
  php.ini to use and php.ini settings of its own, the PHP threads, the
  limits, the HTTP and gRPC servers (address, public directory, static
  files, compression, timeouts, metrics, health, TLS) and the detectors;
  `server.php` keeps the routes. `cairo serve` with no file reads
  `cairo.yml` in the current directory (or `--config`, `CAIRO_CONFIG`),
  and the App of `server.php` starts from it: `$app->http()` with no
  address returns the file's server. The file is strict: an unknown key,
  a key twice or a value of the wrong type stops the server with the
  file's line and the key, and so does a setting that both the file and
  the code set. Values may name the environment (`${PORT:-8080}`). With a
  `cairo.yml` and no `php_ini` in it, PHP has Cairo's defaults alone: no
  php.ini that `$PHPRC` or PHP's search would find. `cairo php` in the
  app's directory has the same php.ini and settings. The file is read by
  the public package `github.com/cairophp/cairo/config`, which the
  cairo CLI (cairophp/cli) shares.

- An admin API on a Unix socket, for the CLI and for scripts on the same
  machine: `GET /v1/info`, `/v1/stats`, `/v1/config` and `/v1/logs`
  (`?follow=1`), and `POST /v1/reload`, `/v1/drain` and `/v1/stop`. A
  server with a `cairo.yml` has it (`admin.socket`, `--admin-socket`):
  the socket is in a directory that the user alone may use, so only the
  user who runs the server reaches it, and never through a server's port.
  `cairo admin info|stats|config|reload|drain|stop|logs [-f]` speaks to
  it from the app's directory, and the package
  `github.com/cairophp/cairo/admin` is its client.

- A release has `cairo-skills.tar.gz`, the skills that `cairo skills
  publish` writes, listed in `SHA256SUMS`: the CLI fetches them for the
  version an app runs on. The images have the binary under the name
  `cairo-runtime` too, the name the CLI gives the runtime.

- Datadog's tracer (the `ddtrace` extension) in fiber and isolated mode
  with nothing to write: each HTTP request has its own trace, with
  `web.request` as its root, the route's pattern as its resource and the
  status, and the spans of the tasks it starts with `async()` are in it.
  A gRPC call has its own trace the same way (`grpc.server`, the service
  and method as resource, the status code, an error where it failed), and
  so does a handler of `$app->handle()` that Go calls (`cairo.handler`).
  Before, an app had to open a span around each handler itself, which a
  framework has no place for (Laravel behind the runtime or the Octane
  driver: 6 requests arrived as hundreds of one-span traces), and hand it
  to each task. Cairo sets `datadog.trace.generate_root_span` and
  `datadog.trace.auto_flush_enabled` as a thread starts. It is made with
  the tracer's own hooks, so nothing runs for it where the extension is
  not loaded.

- Native routes: an HTTP route that a Go handler compiled into the binary
  answers by itself, with no PHP thread. Go registers a plain `net/http`
  handler with `cairo.Route("chirps.feed", h)`, and `server.php` declares
  the route with its language, `$http->get('/api/chirps', new
  Cairo\Http\GoRoute('chirps.feed'))`. In Rust a route is `route
  "chirps.feed" => feed` in `cairo::module!`, a `fn(&cairo::Context,
  cairo::Request) -> cairo::Response` on the `http` crate's types, which
  runs as a function that waits does, and `server.php` names it with `new
  Cairo\Http\RustRoute('chirps.feed')`. The server does not start when
  the binary has no route of that name in that language. The middleware
  of `use()`, the metrics, the traces, the timeout, `compress()` and
  `post_max_size` apply; PHP, a framework's middleware and its
  authentication do not. `cairo funcs` lists the routes with their
  language. The boundary to a Rust library is number 3: a library is
  built again with the crate of this release.

- Time slices, in fiber mode and on with nothing to set: a request whose
  PHP code has computed for 5 ms gives way to the thread's other
  requests and goes on when they have had their turn. Fibers do not
  interrupt one another, so one request that computed for 200 ms kept every
  request that had begun on its thread waiting that long. Measured on 2
  CPUs and 2 PHP threads, 32 connections on a page that waits 2 ms beside
  one request after another of 200 ms of PHP: the page's 90th percentile
  was 184 to 197 ms and is 3.9 to 4.2, where Go's own server has 3.7 to
  3.8, and the page is answered 81,000 to 85,000 times in 8 s where it was
  47,000 to 48,000 (Go: 85,000 to 86,000). The heavy requests take as long
  as before. A slice is CPU time: a thread that the system keeps off its
  CPU (more threads than CPUs, a container at its limit) or that one call
  holds has not computed, so with no heavy request beside them the requests
  of an ordinary app are not switched. Nothing looks at the threads
  meanwhile: each PHP thread has a timer on its own CPU time, which it
  sets again as it goes from one request to the next, and the thread that
  ends the slices sleeps until a timer tells it that a request has
  computed for a slice. A server whose requests each compute for less than
  half a slice never wakes it (a first version looked at the threads once
  a slice, which cost a Laravel and a Symfony page 1.3 to 1.6% more CPU
  where 4 PHP threads shared 2 cores). On a kernel with a tick of 4 ms the
  first slice of a request can be up to 4 ms longer; the slices after it
  are exact. `$app->timeSlice(0.01)` sets the
  length in seconds (0.001 to 60) and `0` turns them off, as do
  `cairo serve --time-slice 10ms` and `CAIRO_TIME_SLICE`. A fiber gives way
  only where nothing but its own PHP code is under way: not inside one
  call of a C function or its callback
  (`usort()`'s comparison; the callbacks of `array_map()` and its kin
  are fine), an autoloader or an `include_once`, a method PHP calls by
  itself, a destructor, an error or output handler, a `Fiber` of the app's
  own, nor while an error handler is on that the code set since its last
  wait. A slice that is over inside a call that PHP's C code made (a
  model's attribute read through `__get()`) ends once that call has
  returned, from PHP 8.4 (PHP 8.3 takes an interrupt that is asked for
  from inside the interrupt at the same place again): beside a request of 43 ms that reads its rows that way, the
  page that waits has a 99th percentile of 11 ms, where the slice was left
  to end when it happened to be asked for between two such calls and the
  page had 81 ms. And only where PHP looks for an interrupt, at a jump, as a function
  begins and after a call: a tight loop that the JIT compiled whole can
  have almost no such place, and keeps its thread until it is done. A slice
  is no second CPU: long work still belongs in `offload()`,
  and `heavyRoutes()` and the slow request log still report what a request
  computed between two waits of its own. A request that has had a whole
  slice goes on with slices a quarter as long (1 ms at least) until it
  waits: it has shown that it computes, and the requests beside it then
  wait a quarter as long for each of their turns. With every slice the
  same, three requests at a time of 200 ms of PHP on 2 threads left the
  page that waits a 90th percentile of 91 to 104 ms and 12,000 to 14,000
  answers in 8 s; with the shorter slices it has 7.9 to 8.1 ms and 47,000
  to 49,000 (Go: 40 to 41 ms and 9,500 to 9,900), and the heavy requests
  take 333 to 436 ms each where they took 305 to 343 (Go: 346 to 366).
- `Cairo\keepTurn()`: the calling fiber keeps its turn until it next waits,
  so no time slice ends before. For the few statements that read a value
  the thread's requests share, compute and write it back.

### Changed

- **Between two waits, another request of the thread can now run.** Before
  time slices, code that did not wait ran alone on its thread until it did,
  and code could count on that for what the thread's requests share (a
  static, an object that outlives a request): read, compute, write back.
  A slice can end between any two statements of such code. Most of it does
  no harm twice (a cache is filled two times); where it does, call
  `Cairo\keepTurn()` first, keep the state on the request instead, or turn
  the slices off (`--time-slice 0`). A task that `async()` starts still
  runs at once, on the slice of the code that started it: where that slice
  ends inside the new task, the task gives way and the code that started
  it goes on, so a task can begin after one that was started behind it. What is one request's own (locals,
  `Context` values, a request-local static, a world's statics) is not
  touched by this. `cairophp/laravel` counted on it in one place, its
  pooled Predis connection: the release after 0.4.0 keeps its turn there.
- `detectBlocking()` reports what holds a thread: one long call of a C
  function, a blocking wait, and PHP code where no fiber is switched (the
  comparison of a `usort()`). A plain loop in PHP is no longer reported in
  fiber mode, because it no longer holds its thread; `heavyRoutes()` names
  the route that computes. `examples/blocking` has `/sort` for the report.

- The images run `cairo serve` instead of `cairo serve server.php`: the
  `app.entry` of the app's `cairo.yml`, or `server.php` as before where
  there is none.

### Fixed

- An extension that writes its table of object handlers again for every
  object it makes (phpredis does, in every release so far) could end the
  server on more than one PHP thread: a thread that freed such an object
  while another made one read a half-written table, skipped the
  extension's free handler and freed the wrong memory. The objects of such
  a class now have a table of handlers that Cairo owns, which nothing
  writes again. It applies to the extensions on the non-blocking list,
  where phpredis is by default.

## [0.17.0] - 2026-12-15

A request costs less CPU with nothing to set: `cairo serve` asks the
kernel for huge pages for opcache's memory, a Symfony or Laravel request is
made as a front controller under PHP-FPM makes it, a request's headers are
written for PHP in one pass, and mysqlnd's statistics are off. Measured on
one machine against 0.16.1, each with the Laravel and Symfony runtimes of
its day: a Laravel page 10% less CPU, a Symfony page 5 to 7% less, a plain
PHP page 3 to 6% less. The static binaries and the image have curl 8.24.0.

**Upgrading from 0.16.** Nothing changes in an app's code. Three things are
different once it runs: a Symfony or Laravel request has the headers its
client sent and no others (no `User-Agent`, `Accept`, `Accept-Language` or
`Accept-Charset` that Symfony made up), `mysqli_get_client_stats()` and its
kin show zeroes unless `php.ini` says `mysqlnd.collect_statistics = 1`, and
curl refuses a certificate that names its host in the common name alone.
Update the stubs package to `^0.17`, and the tags of the image and of the
builder image to `0.17`; an app with native functions builds its binary
again with that builder. A Laravel app takes `cairophp/laravel` `^0.4`,
whose threads request a page the app does not have before they serve, and
a Symfony app `cairophp/symfony-runtime` 0.2.2, which sends its response
once.

### Added

- `cairo serve` asks the kernel for huge pages (2 MiB) for the part of
  opcache's memory that is in use, the compiled scripts and the JIT's code,
  which every request walks through: the kernel collapses it into huge pages
  while the server runs (Linux 6.1 and newer; an older kernel, or one with
  transparent huge pages off, changes nothing). It does so with the JIT
  and without it: opcache's memory is put at an address where huge pages
  fit, which without the JIT the kernel does not do by itself. PHP's own
  `opcache.huge_code_pages` does nothing under Cairo. Measured with both
  servers side by side on one CPU: a Laravel request costs 6% less CPU (7.5%
  on a page with no query, 5.3% on one that reads a row), a Symfony page 2
  to 3% less, and a plain PHP page the same within 1%. A server has a few
  MiB more memory in use (2 to 4 measured), because a huge page that is
  partly used is wholly there. `--huge-pages=false` or
  `CAIRO_HUGE_PAGES=off` turns it off. PHP's heaps are left on small pages:
  on huge pages (`USE_ZEND_ALLOC_HUGE_PAGES=1`, PHP's own switch) they
  measured nothing more.

### Changed

- A Symfony or Laravel request is made as a front controller under PHP-FPM
  makes it (`Request::createFromGlobals()`): from what the superglobals
  would hold, by the request class's constructor or the factory the app
  gave Symfony (`Request::setFactory()`). It was made with
  `Request::create()`, which is for tests: it parsed a URL built for it,
  wrote the query string anew and gave the request headers its client did
  not send. So a request whose client sent no `User-Agent`, `Accept`,
  `Accept-Language` or `Accept-Charset` now has none (it had `Symfony`,
  `text/html,...`, `en-us,en;q=0.5` and `ISO-8859-1,...`), a `POST` with no
  `Content-Type` has none (it had the form's), and `getRequestUri()` and
  `QUERY_STRING` are the client's own text (`?a[]=1`, not
  `?a%5B0%5D=1`). Measured side by side: a Symfony hello costs 6% less CPU
  and a page that reads the database and renders a template 3% less, with
  the Symfony runtime that sends its response once; a Laravel hello 3%
  less and a page that reads a row 1%.
- A request's headers are written for PHP in one pass over what Go read:
  which names reach PHP (letters, digits and `-`, as before), their order
  and the bytes PHP reads are made together. Before, a handler in front of
  the routes walked the headers and deleted the names that are left out,
  and the encoder collected, sorted and wrote them. PHP gets the same headers
  in the same order. A plain PHP page with a browser's 13 headers costs 3%
  less CPU (45 to 44 us); a Laravel or Symfony page, which is ten times
  that, measures the same.
- `cairo serve` starts with `mysqlnd.collect_statistics` off, which every
  guide for Cairo told an app with MySQL to put in its `php.ini`: mysqlnd
  counts each packet under one lock of the process, and the PHP threads of
  a server queue for it (a plain PHP page that reads one row: 5% less CPU
  with two threads on one CPU; a page of three queries on four threads:
  594 to 445 us; a Laravel page that reads a row 1% less). So
  `mysqli_get_client_stats()`, `mysqli_get_connection_stats()` and
  `phpinfo()` show zeroes unless `php.ini` says
  `mysqlnd.collect_statistics = 1`, which still counts. `cairo php` keeps
  PHP's default.

### Security

- The static binaries and the image have curl 8.24.0 (from 8.23.0), which
  fixes 19 flaws of curl's, among them two uses of freed memory that a
  build like the binary's has (CVE-2026-111954, an upload whose reader
  fails at a redirect, and CVE-2026-111952, in curl's code for OpenSSL).
  With it, curl on OpenSSL no longer takes a certificate's common name for
  its host: a certificate with no subject alternative names (an old
  self-signed one, most often) fails `curl_exec()`'s check of the host, as
  it fails Go's and a browser's. curl 8.24.0 has no NTLM any more, which
  the binary's curl was built without before.

## [0.16.1] - 2026-12-13

Tracing extensions can run, a shared phpredis client is safe with nothing
to set, and `'auto'` threads follow a container's CPU limit. No change to
the PHP API: an app on the image tag `0.16` and the stubs `^0.16` has
nothing to change. An app that was sized by the machine's CPUs inside a
container with a CPU limit names its number of threads.

### Changed

- A loaded phpredis is on the list of extensions that fibers wait in with
  no line of the app (`Hook::LOADED`), one fiber at a time on each
  connection, as memcached and mongodb are: tasks that share a client each
  get their own replies, and fibers with a client each are inside the
  extension together. A call costs the same as before (1,077 requests a
  second of 50 commands each against 1,074). `$app->blocking(['redis'])`
  takes it off the list.
- `'auto'` threads, the default of `threads()` and `offloadThreads()`, are
  one for each CPU the process may use: in a container with a CPU limit
  that is the limit (2 at least), where it was the CPUs of the machine.
  Each thread boots the app, so a container limited to 2 CPUs of a 12-CPU
  host started 12 request threads and 12 offload threads. With
  `GOMAXPROCS` set, `'auto'` counts the machine's CPUs as before.

### Fixed

- Cairo takes one of PHP's reserved pointers, where it took five. PHP has
  six for the whole process, and an extension that keeps something of its
  own for each fiber or function asks for one as it starts: a tracer
  (Datadog's ddtrace), a profiler, a debugger. With opcache's one and
  Cairo's five none was left for it. What Cairo keeps for a fiber is now
  one block behind its one pointer.

## [0.16.0] - 2026-12-11

A server that gets more requests than it can run keeps answering. The
requests that wait are handed out newest first once the oldest has waited
0.1 s, and `App::maxQueueWait()` can refuse one that has waited too long
with a 503. The binary is built with Go 1.27.5 and the newest versions of
its dependencies, which six security advisories named.

**Upgrading from 0.15.** Nothing changes in an app's code. Two things are
different once it runs: requests that wait are no longer always served in
the order they came (`$app->newestFirstAfter(0)` keeps that order), and in
fiber mode a request whose client left while it waited is never begun.
Update the stubs package to `^0.16`, and the tags of the image and of the
builder image to `0.16`; an app with native functions builds its binary
again with that builder. A Laravel app takes `cairophp/laravel` `^0.3` and
`cairophp/laravel-octane` `^0.5` for the two settings.

### Added

- `App::newestFirstAfter()` and `App::maxQueueWait()`: what a server does
  with more requests than it can run. Requests wait for a PHP thread in
  isolated and classic mode, and for a place of `maxInFlight()` in fiber
  mode. Once the one that has waited longest has waited 0.1 s (the default
  of `newestFirstAfter()`; 0 keeps the order of arrival), the newest goes
  first: under overload the oldest is the one closest to its client's own
  timeout, and a server that kept the order answered nobody in time. At 3
  times its capacity, with clients that give up after 5 s, a server of 250
  requests a second gave 95 good answers a second and gives 252.
  `maxQueueWait()` (off by default) refuses a request that has waited that
  long, right then: a 503 with `Retry-After`, a gRPC call UNAVAILABLE.

### Changed

- A request whose client left while it waited is never begun, in fiber mode
  too. There it waits in its thread's inbox, and it used to begin once the
  thread was free and end at its first wait with `Cairo\Context\Canceled`,
  or run to its end when it never waited.
- The requests that wait for a PHP thread in isolated and classic mode are
  kept in a linked hash map, so one whose client left is out of the queue
  at once, wherever it is in it.

### Security

- Cairo builds with Go 1.27.5 or newer (`go.mod`), and golang.org/x/net is
  0.65.0. Six advisories name Go 1.27.4's net/http, its HTTP/2,
  mime/multipart and encoding/json, and x/net 0.63.0 (GO-2026-7037,
  GO-2026-7038, GO-2026-7039, GO-2026-7049, GO-2026-7051, GO-2026-7052),
  which `govulncheck` reports for a build with them.
- Every Go module is at its newest version, among them grpc-go 1.86.0,
  OpenTelemetry 1.48.0, coder/websocket 1.8.16, the Mercure hub 1.1.8,
  golang.org/x/crypto 0.61.0 and golang.org/x/sys 0.51.0. The lock files
  of the Rust code take serde 1.0.230, the static binary is built with
  libzip 1.11.4, and the builds check with govulncheck 1.11.0.

## [0.15.4] - 2026-12-10

Faster answers, bodies and overload, and idle fibers that follow the load.
No change to the PHP API: an app on the image tag `0.15` and the stubs
`^0.15` has nothing to change.

### Changed

- An answer of 2 KiB or more leaves for its client from the memory PHP's
  thread handed over, with no copy in Go, where that began at 32 KiB. A copy
  was garbage for Go's collector besides its own time: with answers of
  16 KiB it ran 36 times a second, and runs 10 times now. A route that only
  answers serves 5 to 6% more requests a second at 2 to 4 KiB, 15% more at
  8 KiB, 25% more at 16 KiB and 44% more at 30 KB, on two cores. Smaller
  answers are copied as before (#180).
- A request body that comes without its length (`Transfer-Encoding:
  chunked`) is read into 8 KiB first, where it began with 64 KiB, and that
  buffer doubles as the body fills it. A JSON POST of 270 bytes sent that
  way is served 25 to 60% faster, and such a body holds at most twice its
  size of the server's body budget (`maxBodies()`), or 8 KiB, where each
  held 64 KiB from before its first byte. A body of 12 KB sent that way is
  served 4% faster, one of 50 KB 3% slower and one of 100 KB 2% slower: its
  buffer is allocated once or twice more on the way. A body with a
  `Content-Length` is read as before (#180).
- A PHP thread keeps as many idle fibers as its load used (1,024 at most),
  where it kept 64, and gives them back after it: every second half of those
  that nothing took are ended, down to 8. A fiber that ends unmaps its
  stack, which interrupts every CPU that runs a thread of the process, so a
  thread with more than 64 requests waiting at once paid that for each of
  the others: with 1,024 requests waiting 20 ms each on two threads and two
  cores, 38,100 requests a second against 28,300, and a p99 of 40 ms against
  60. With 64 or fewer waiting nothing changes. A quiet thread holds 8 idle
  stacks, not 64 (#181).
- When every PHP thread's inbox is full (4,096 events each), the requests
  that wait stand in a line and the first of them looks for room every
  millisecond, where each looked for itself. With 10,000 requests waiting
  for one thread, Go's threads took 6% of a CPU for it, where they took 158%
  and left the PHP thread 42% of its own: 49 requests a second against 43
  (#180).

## [0.15.3] - 2026-12-09

Fixes for pools and for the command line, and offload threads that boot
only when they are used. No change to the PHP API: an app on the image tag
`0.15` and the stubs `^0.15` has nothing to change.

### Changed

- An offload thread runs `server.php` when its first job comes, where it ran
  it as the server started, unless the app names a number of offload threads
  (`$app->offloadThreads(n)`, `--offload-threads N`), which then boot at the
  start as before. An app that never calls `offload()` no longer boots once
  more for each CPU core: a Laravel app on four cores booted 5 times where it
  booted 9, and held 8 MB less. The first job of each offload thread waits
  for the app's boot on it (25 ms for that app) (#176).

### Fixed

- The binary started with no argument and a script on its standard input
  (a pipe, a file or a socket) runs the script, as `php` does: PHPUnit runs
  a test in its own process that way, `PHP_BINARY` alone with the code on
  stdin, and got Cairo's usage instead. At a terminal, or with nothing on
  stdin, `cairo` alone still prints the usage (#177).
- A fiber that waits for a connection of a `Cairo\Pool` with no
  `acquireTimeout` stops waiting when its request ends: at its deadline, or
  when it is cancelled. The wait ended only when a connection came back, so
  a request that kept the pool's last connection while a task of its own
  waited for one (`async()`, Laravel's `Concurrency::run()`) never ended: its
  client got the 504, and the request stayed on the thread with its
  connection and its place of `maxInFlight()`. A thread whose requests all
  did so served nothing more until the server was restarted (#178).
- `Cairo\Pool::get()` has the fiber's context give the connection back
  once. It did so again at every `get()` that followed a `put()`, and each
  was kept until the fiber ended: over 400 bytes and 0.4 µs for each statement of
  a request that gives its connection back after every one (Laravel's
  `--pool=statement`, and each Redis command there) (#178).

## [0.15.2] - 2026-12-07

One new command, for the coding agents that help build apps on Cairo. No
change to the PHP API or to how a binary serves: an app on the image tag
`0.15` and the stubs `^0.15` has nothing to change.

### Added

- `cairo skills publish` writes skills for coding agents into the app in
  the working directory: `cairo` (the modes, HTTP and gRPC, the concurrency
  API, non-blocking extensions, native functions in Go and Rust,
  deployment, pitfalls), and with `--laravel` or `--symfony` the skill of
  that framework's package. They go to `.agents/skills`, which Codex,
  Copilot, Cursor and Gemini CLI read, and `.claude/skills` for Claude
  Code, or to each `--dir` given. The `cairo` skill has the full
  documentation beside it as Markdown (`docs/`). The skills are in the
  binary and name its version, so publishing again after an upgrade brings
  them up to date (#174).

## [0.15.1] - 2026-12-07

One change, to the lock files of the Rust code: serde_json is 1.0.157,
because an advisory (RUSTSEC-2026-0649, "Deserializing RawValue from Map
skips JSON validation") names 1.0.156. The binaries are as in 0.15.0, and no
change to the PHP API.

### Security

- The lock files of the crate `cairo` (`rust/cairo`), of the example
  (`examples/native-rust`) and of the tests' Rust library take serde_json
  1.0.157. The crate does not use `RawValue`, which the advisory is about,
  so no binary of 0.15.0 was exposed; but the builder's `cargo audit`
  (`--strict`) refused to build the tests' library, so the builder images
  are checked again on a lock file that passes. An app's own library is
  built as its own `Cargo.lock` says: one that pins serde_json 1.0.156 is
  refused by `--strict` and reported otherwise, and `cargo update -p
  serde_json` moves it on (#172).

## [0.15.0] - 2026-12-07

Native functions are PHP functions now, and they can be written in Rust. A
function that an app registered is its own PHP function in the namespace
`Native\` (`geo.distance` is `Native\Geo\distance()`), with the fields of
its argument as its parameters. An app's library in Rust, built on the crate
`cairo`, registers functions that PHP calls the same way, calls PHP's
handlers back, and is built into the binary by the builder images whose tag
ends in `-rust`. And a crash at start that came once in a few hundred starts
is fixed.

**Upgrading from 0.14.** Nothing changes for an app that has no native
functions. One that has them gets a PHP function for each, in the namespace
`Native\`, which is for these alone: a function of the app's own with the
same name in that namespace would be declared twice, and two registered names
that PHP takes for one (`user_profile.get` and `userprofile.get`) stop the
binary at start with both names. `Cairo\Native::call()` works as before.
Update the stubs package to `^0.15`, and the tags of the image and of the
builder image to `0.15`.

### Added

- A native function is a PHP function of its own: `geo.distance` is
  `Native\Geo\distance()`, in the namespace `Native\`, with the words
  before the last as PSR-4 writes a namespace (`user_profile.get` is
  `Native\UserProfile\get()`). The fields of the function's argument are
  its parameters, by their `json` names and in the struct's order, so a
  call is `distance(from: $a, to: $b)` or `distance($a, $b)`, and PHP
  checks the count, the names and the types of the arguments as it does
  for any function. The last fields that are pointers or `omitempty` may
  be left out. An argument that is no struct is the one parameter, an
  array. The binary makes the functions when it starts, from the functions
  that were registered and from nothing else; two names that PHP would
  take for one stop the binary at start. `Cairo\Native::call()` stays as
  it is, and the two answer alike.
  A quick function whose parameters and result are numbers and bools gets
  them with nothing packed. Measured on one thread of a cloud VM, PHP 8.6,
  `Native::call()` against the function itself: four floats to a float
  220 ns to 115 ns, two points to a float 415 ns to 370 ns, an order of
  nine fields 2.1 µs either way. A request on four threads that makes 100
  calls with numbers: 47,100 to 62,700 requests per second; with 10 calls,
  or with arrays in the arguments, the difference is within the noise of
  the measurement.
- `cairo funcs --stubs DIR` writes the native functions as PHP stubs for
  editors and static analysis, a file for each namespace
  (`DIR/Native/Geo/functions.php`), and `cairo funcs` shows the PHP
  function of each.
- Native functions written in Rust. An app's library (a `staticlib`) is
  built on the crate `cairo`, in `rust/cairo` of this repository, and
  linked into the binary: a function takes a type that serde reads and
  returns a `Result` of one that serde writes, and `cairo::module!`
  registers each under its name, as `quick` (on the PHP thread) or `waits`
  (with a `cairo::Context` that has the deadline and tells when the
  request ended, while only the fiber is suspended). PHP calls them as it
  calls Go's: `Native::call()`, and each as its own PHP function, whose
  parameters are the fields of the argument's type (the last fields that
  are `Option` may be left out); `cairo funcs` and the stubs list them.
  A failure is an `Err` with a kind, a panic fails its own call as
  `internal`, and a call that waits holds a thread for its length, so 64
  run at a time (`CAIRO_NATIVE_WAITS`). The crate has two dependencies,
  serde and serde_json, and builds from Rust 1.82 on.
  A quick function in Rust is called from C with no Go on the way.
  Measured on one thread of a cloud VM, PHP 8.6, the same function in Go
  and in Rust as its own PHP function: two ints 95 ns and 32 ns, four
  floats to a float 113 ns and 55 ns, two points to a float 355 ns and
  238 ns, an order of nine fields 2.2 µs and 1.6 µs. Requests on four
  threads, medians of five runs: with 100 calls of the order, 10,700 and
  15,400 requests per second, and with 100 calls on two points, 38,500
  and 48,600; with 10 calls, or with 100 calls on numbers alone, the two
  are within the noise of the measurement. A function that waits costs
  more in Rust than in Go: 1.3 µs against 0.8 µs for one that returns at
  once.
- The builder takes an app's library in Rust: `cairo-build --with-rust
  /app/rust -o /app/bin/cairo`, in the images whose tag ends in `-rust`
  (`ghcr.io/cairophp/cairo-builder:0.15-php8.6-rust`, and `-gnu-rust` for
  glibc), which have Rust 1.97 in them. The directory has the package with
  its `Cargo.toml` and its `Cargo.lock`, and cargo builds what the lock
  file says and nothing newer; Go modules (`--with`) go into the same
  binary. `cargo audit` looks up the lock file's crates among the known
  vulnerabilities before anything is built: they are reported, and with
  `--strict` nothing is built. As for Go modules, such a binary has no
  Mercure hub unless `--mercure` asks for it.
- Rust calls PHP: `cairo::call(ctx, "orders.paid", &order)` runs the
  handler that `server.php` declared with `$app->handle()` and returns
  what it returned, read into a type of the caller's, as `cairo.Call`
  does for Go. A function that waits can call, under its own context: the
  handler runs as a request does, in a fiber of a PHP thread, and ends
  with the call that asked. A failure is an `Err` with its kind: the
  handler's own, `php`, `unknown_handler`, `result`, `canceled` or
  `deadline_exceeded` when the context ended first, and `reentrant` for a
  call that could only wait for itself. And `start "name" => function` in
  `cairo::module!` is a function that the server runs beside its requests
  once it has started (a consumer, a timer), under a context that ends
  when the server stops, as `cairo.OnStart` has it; PHP gets no function
  for it. A Rust function that waits and is called from a handler that
  another one is waiting for is refused as `reentrant`: it would wait for
  one of the places that the first holds. The example
  (`examples/native-rust`) has a watcher that asks PHP which services to
  check and tells PHP when one changes.

### Changed

- A call of a quick native function (`cairo.QuickFunc`) costs less than
  half. `Cairo\Native::call()` is written in C for it: it knows the
  function by a number, Go reads the arguments where the PHP thread packed
  them and writes the result into room on that thread's stack, and what the
  function's argument and result types need is found once, when the
  function is registered, with the memory for the two kept between calls
  and zeroed after each. Measured on one thread of a cloud VM, PHP 8.6: a
  function with no arguments 0.34 µs to 0.14 µs, with two points of two
  floats 0.86 µs to 0.37 µs, with an order of nine fields and two items in
  and out 3.5 µs to 1.8 µs. A request that makes 10 calls: 20,700 to
  22,900 requests per second on four threads, and one that makes 100:
  7,600 to 13,500. Nothing changes in how a function is written or called.
- Reading the arguments of a Go operation costs less for a struct of two
  fields or more (four floats 140 ns to 80 ns): the decoder of a type is
  made once, as its encoder is. This is in every operation that PHP calls,
  and in a native function that waits (`cairo.Func`).

### Fixed

- A server that crashed in `malloc()` or did not come up, once in a few
  hundred starts of a binary that showed it at all. With its JIT on,
  opcache reads the map of the process for free room near PHP's code and
  then maps its shared memory there at a fixed address, which replaces
  whatever is mapped at that address: PHP counts on being the only thread
  while it starts. A thread of Go's that mapped memory between the two
  steps (its allocator's arena, its stack) had it turned into zeroes. While
  PHP starts, that one kind of mapping now refuses an address that is
  taken, and opcache maps its memory where there is room, as it does when
  it finds none near the code. Nothing was written over in 3,000 starts
  that crashed 1 time in 200 before.

## [0.14.0] - 2026-12-06

Native functions: Go code of your app, compiled into the binary, that PHP
calls by name (`Cairo\Native::call()`), and PHP handlers that your Go code
calls by name (`$app->handle()`, `cairo.Call()`). The builder image,
`ghcr.io/cairophp/cairo-builder`, makes such a binary from your Go modules,
for each PHP, on musl and on glibc; this release is its first.

**Upgrading from 0.13.** Nothing changes for an app that uses none of the
new API. Update the stubs package to `^0.14`, and the image tag to `0.14`.

### Added

- Native functions: Go code of your app, compiled into the binary and
  called from PHP by name. In Go, `cairo.Func("geo.geocode", fn)` registers
  a function that may wait: it runs on a goroutine under the request's
  context while the fiber that called is suspended, so its PHP thread
  serves other requests meanwhile, and it ends with the request's deadline,
  a client that left or `cancel()`. `cairo.QuickFunc("geo.distance", fn)`
  registers one that only computes: it runs on the calling PHP thread. In
  PHP, `Cairo\Native::call('geo.distance', ['from' => $a, 'to' => $b])`
  passes an array, which is read into the function's argument struct by its
  `json` tags, and returns the result as PHP values, with no JSON text in
  between and strings that may hold any bytes. A failure is a
  `Cairo\NativeException` whose `kind` is the function's own
  (`cairo.Error{Kind: "not_found"}`) or one of `unknown`, `arguments`,
  `error` and `internal`; a function that panics fails its own call and the
  server goes on. Only a registered name can be called: a name that comes
  from a request reaches nothing else in the binary. Measured on one thread
  of a cloud VM: a quick function with no arguments 0.39 µs, with two
  points of two floats 0.76 µs, and a function that waits 1.4 to 2.2 µs
  when it is alone on its thread. `examples/native` has an app.
- The builder: `ghcr.io/cairophp/cairo-builder` builds a static binary with
  your Go modules in it, the code that registers your native functions.
  `docker run --rm -v "$PWD:/app" ghcr.io/cairophp/cairo-builder:0.14-php8.6
  --with github.com/acme/geo@v1.2.0 --with /app/go/billing -o /app/bin/cairo`
  adds a module at a version and one from a directory, or use the image as
  a stage of your own Dockerfile (`RUN cairo-build ...`). There is an image
  for each PHP, on musl and on glibc (`-gnu`, the binary that loads
  extensions). Every `--with` value is checked by Go's own rules for a
  module path and a version before anything runs, and a version has to be
  a full one (`v1.2.0`, not `latest`). The build looks for known
  vulnerabilities in the Go modules it reaches (`govulncheck`) and reports
  them; `--strict` builds nothing when there is one. A binary of the
  builder has no Mercure hub unless `--mercure` asks for it: the hub is
  under the AGPL-3.0. `cairo version` lists the modules of such a binary,
  each with its version and checksum.
- Go calls PHP: `$app->handle('orders.paid', fn (array $order, Context $ctx) => ...)`
  declares a handler by name in server.php, and your Go code runs it with
  `cairo.Call(ctx, "orders.paid", order, &result)`. A call runs as a
  request does: in a fiber of a PHP thread, so 50 calls whose handlers each
  wait a second are answered by one thread in a second, under a context
  that ends with the caller's, and with its route (`handler:orders.paid`)
  in the slow request log. What the handler returns crosses back as a copy;
  an exception fails the call with its kind (`Cairo\NativeException`), or
  as `php` with its message. `cairo.OnStart(fn)` starts what lives beside
  the requests, a consumer of a queue or a timer, once the server runs, and
  its context ends when the server stops. Go reaches only the handlers that
  server.php declared. A call that could only wait for itself is refused
  at once (`reentrant`): from a `QuickFunc`, and from inside a `Func` in
  isolated or classic mode or with `maxInFlight()`. Measured on one thread
  of a cloud VM: 50 µs for a call alone (the thread is woken for it, as for
  a request), and 220,000 to 390,000 calls a second when they come 8 to 64
  at a time. `examples/native` keeps the app's stores in Go this way.
- `cairo funcs` lists the native functions of a binary: each name, whether
  it runs on the calling thread or waits, and its types.
- The wire format between Go and PHP has a version (1) and a file of
  examples that every decoder must agree on, valid and malformed
  (`internal/wire/testdata/vectors.txt`); the decoders in Go and in C are
  tested against it.

## [0.13.4] - 2026-12-06

One change, for the static binary on musl for x86-64: it copies memory
faster. Nothing to configure and no change to the PHP API.

### Changed

- The static binary on musl for x86-64 (the default download, and the
  Alpine image) copies memory with a routine of its own. musl's `memcpy()`
  there is a plain loop, and PHP copies memory all the time, mostly a few
  dozen bytes whose number differs from call to call: such a copy took 25
  to 35 ns in the binary against 4 to 5 ns with glibc's, and one of a few
  KiB around twice as long. The binary now brings `memmove()` and
  `memcpy()` for everything linked into it: one routine on SSE2, which
  every x86-64 CPU has, with `rep movsb` for the long copies of a CPU that
  reports a fast one, so it still starts on any x86-64 CPU. Measured with
  only that routine replaced in the released 0.13.3 binary: on one thread a
  loop of SHA-256 over short strings is 6% faster, encoding and decoding
  JSON 5%, and building HTML from strings 18%; a Symfony and a Laravel app
  under load answer 3 to 4% more requests a second on a page that mixes
  queries, HTTP calls and hashing, and 4 to 11% more on a route that only
  hashes, with the same memory. A hello page is level within the noise of
  the runs. The glibc binaries (`-gnu`), the `-trixie` images and arm64 are
  as before.

## [0.13.3] - 2026-12-06

One fix, for `cairo php`: `bin/console` and Composer's scripts work again
in a Symfony app that has the bundle of cairophp/symfony-runtime 0.2.
Nothing changes for a server. The image tag `0.13` stays as it is.

### Fixed

- `cairo php`: a script that looked for a class in the `Cairo` namespace
  which does not exist ended with a fatal error (`Failed opening required
  '.../loader.php'`). A framework does that for the classes a package might
  have: Symfony asks for the extension class of each bundle, so
  `bin/console`, and the scripts Composer runs after an install, failed
  under `cairo php` in an app with the bundle of cairophp/symfony-runtime
  0.2.0. An autoloader that is meant for scripts which are served tried to
  load the runtime again, whose files the command line has removed by then;
  it is no longer registered where the runtime is already loaded.

## [0.13.2] - 2026-12-06

Two fixes for apps that are served as they are. The default static binary
runs PHP's code for the CPU it is on, which PHP's build leaves out on musl:
hashing, base64 and their kin are as fast as in the glibc binary. And in
fiber mode PHP's default locale is each request's own, which a Symfony app
that is served side by side counts on. The image tag `0.13` stays as it is.

**Upgrading.** One thing to check, in fiber mode only: an app that set the
default locale (`Locale::setDefault()`) once, in the first request of a
thread and for all that follow, sets it while it boots instead. What a
request sets now ends with that request.

### Changed

- The static binary on musl (the default download, and the Alpine image)
  is built with PHP's code for the CPU it runs on. PHP's configure leaves
  that code out on musl, so SHA-256 never used the SHA extensions and
  base64, `crc32()`, `addslashes()` and their kin ran their plain versions:
  a SHA-256 of 50 MiB took 144 ms in the static binary against 31 ms in the
  glibc one. The build now turns it on for x86-64, PHP picks each function
  when it starts by what the CPU has, as its macOS and Windows builds do,
  and the build fails if the code is missing. A PHP 8.6 built for musl with
  and without the switch: that SHA-256 137 ms to 32 ms, with the same
  answers. The glibc binaries (`-gnu`) and the `-trixie` images always had
  it. arm64 is as before.

### Fixed

- In fiber mode PHP's default locale (ext/intl: `Locale::setDefault()`, the
  ini setting `intl.default_locale`) is each request's own, as it is under
  PHP-FPM. A framework sets it for every request (Symfony's
  `Request::setLocale()`), and PHP's formatters read it in C, so a request
  that waited went on with the locale of whichever request had run last on
  its thread, and the next request started with it. A request now starts
  with the locale its thread had when it began to serve (php.ini's, or what
  the booting app set), sees its own `Locale::setDefault()` to its end, and
  what it set ends with it. It costs nothing until two requests with
  different locales take turns on a thread, and then about 90 ns a switch
  between them. Isolated and classic mode are as before. An app that set
  the locale once, in the first request of a thread and for all that
  follow, sets it while it boots instead.

## [0.13.1] - 2026-12-05

The calls that every request makes of the engine cost less: a channel, a
context, a task, and a call into Go, which from a fiber that calls alone
went from 51 µs to 1.9 µs. Nothing to change in an app, and nothing
behaves differently: the image tag `0.13` stays as it is.

### Changed

- Channels and contexts cost less. A `recv()`, a `send()` or a `foreach`
  over a `Cairo\Channel` that has to wait parks its fiber on the channel
  itself, where it went through `select()` and its work for several cases
  before, and `Context::current()` is a method written in C. Measured on
  one machine, PHP 8.6 with the JIT: a round trip between two fibers over
  two channels 1,826 ns to 1,022 ns, `Context::current()` 13 ns to 6 ns,
  `Context::set()` with `get()` 52 ns to 37 ns. Nothing behaves differently.
  `Cairo\Context` now extends a class of the runtime
  (`Cairo\Internal\CurrentContext`), which holds that one method.
- Tasks cost less, and a call into Go on its thread. A task of `async()`
  is the job of its fiber itself, where a closure was made around it, and
  the end of a fiber's context looks before it works. An operation in Go is
  found with no copy of its name, in one table for both kinds, its arguments
  are copied once, and a call on the thread gets a short answer written
  into room of the caller's. Measured on one machine, PHP 8.6 with the JIT:
  `async()` with `await()` 747 ns to 645 ns, a call on the thread 448 ns to
  388 ns. A call from a fiber costs what its hand-over between two threads
  costs, as before. Nothing behaves differently.
- A call into Go from a fiber finds its goroutine awake. An operation that
  found both sides asleep paid two wake-ups of threads, which were all but
  3 µs of it. The goroutine that finished an operation now looks out for
  the thread's next one for 20 µs before it sleeps, and the PHP thread
  leaves it there without waking anyone. Measured on one machine (a cloud
  VM, 4 CPUs, PHP 8.6): a call that a fiber makes alone in a loop 51.1 µs
  to 2.7 µs, from two fibers at once 19.9 µs to 3.0 µs for each, from
  sixteen 2.9 µs to 2.6 µs; a request that makes ten calls in a row, one
  at a time, 1,524 to 2,540 requests a second. A request with one call is
  as fast as it was, calls with more PHP between them than the 20 µs gain
  nothing, and calls from 64 fibers at once cost 2.4 µs where they cost
  2.1 µs. Nothing behaves differently.
- A call into Go from a fiber costs a third less with both sides awake.
  The result of an operation is written straight into memory that its
  goroutine keeps, where it was a map that was encoded, and a short result
  crosses to the PHP thread in a message that the thread's mailbox has of
  its own, where the goroutine allocated one and the thread freed it.
  Measured on one machine (a cloud VM, 4 CPUs, PHP 8.6), for each call: a
  fiber that calls alone 3.0 µs to 1.9 µs, two fibers at once 3.3 µs to
  1.8 µs, sixteen 2.0 µs to 1.8 µs, 64 fibers 1.9 µs to 1.7 µs; a request
  that makes ten calls in a row 2,627 to 2,982 requests a second. Requests
  with one call or none are as fast as they were. Nothing behaves
  differently.

## [0.13.0] - 2026-12-04

C extensions without a line in `server.php`. An extension that waits on
sockets of its own held its PHP thread until the app listed it with
`nonBlocking()`. The ones that were measured (memcached, mongodb, amqp,
ldap, the ODBC and SQL Server drivers and more) are now listed once they
are loaded, each at the fastest level that was right for it. That level is
new for most of them: a gate for each connection (`perConnection: true`),
where requests with a connection of their own wait at the same time and a
connection that requests share still sees one call at a time.

**Upgrading from 0.12.** An app that loads one of the extensions under
Changed and never listed it now has other requests run on the thread while
one waits inside that extension, where the wait held the thread before. One
call is still whole: fibers take turns in the extension, or on each
connection. Two things change for a connection that requests share (a
client kept in a static). The calls of two requests can alternate on it, so
a sequence that must not be interrupted (a transaction) needs a connection
of its own, from a `Cairo\Pool`. And a request's deadline now ends a wait
inside the extension and cuts that connection, as it does for PDO, so the
client must reconnect after a call that failed. `$app->blocking([...])`
keeps an extension as it was, and `$app->hooks(Hook::ALL & ~Hook::LOADED)`
all of them. An app that passes its own flags to `hooks()` adds
`Hook::LOADED` to get the list. Update the stubs package to `^0.13`, and the
image tag to `0.13`.

### Changed

- Loaded extensions that are known to hold the thread are non-blocking with
  no line in `server.php`. Each is listed at the level it was measured right
  at, on connections of their own and on one that fibers share. With a gate
  for each connection: `sockets`, `ftp`, `ldap`, `gearman`, `http`,
  `memcached`, `mongodb`, `ssh2`, `sqlsrv`, `odbc`, `amqp` and PDO's
  `dblib`, `odbc`, `sqlsrv` and `firebird` drivers. Taking turns: `imap`,
  `oci8`, PDO's `oci` driver, `snmp`, `grpc`, `smbclient` and `gnupg`.
  SQLite and dba are left out: no level made them faster. What an app lists
  with `App::nonBlocking()` comes over it, so an extension that is already
  listed keeps its level, and Cairo's own hooks (sleep, streams, curl, PDO
  MySQL and pgsql) are not touched. The process takes 128 entries instead
  of 64.

### Added

- `App::blocking([...])` takes entries off the list, whoever put them
  there: the waits of that extension block the thread as PHP's own do.
  `Hook::LOADED` (in `Hook::ALL`) is the list of loaded extensions as a
  whole: `$app->hooks(Hook::ALL & ~Hook::LOADED)` lists none.
- `App::nonBlocking([...], perConnection: true)`: a level between taking
  turns and `concurrent: true`. The fibers of a thread take turns on each
  connection instead of in the whole extension: a call waits only for the
  fiber that is inside a call on the same object (a method's object, the
  first argument of a function, a PDO statement's connection). Fibers on
  connections of their own wait at the same time, and a connection that
  fibers share still answers each its own. For an extension whose objects
  are each one connection, and for one that puts several objects on a
  connection: what a call on a connection returns (a statement, a result,
  an sftp resource) and what is constructed from one of its objects (a
  channel, a queue) is tied to that connection and shares its gate, as are
  the `Memcached` objects of one persistent id and the
  `MongoDB\Driver\Manager` objects of one URI. An extension that keeps
  something for the whole thread takes turns.

### Fixed

- An extension that takes turns (`App::nonBlocking()`) and calls PHP back
  no longer stops its own callback: a handler of `AMQPQueue::consume()` or
  `GearmanWorker::work()`, or a user function of SQLite, that waits for a
  task which calls the extension waited for a turn that only its own return
  gave, until the request's deadline. While the fibers inside an extension
  are in PHP code that the extension called, a call of another fiber is made
  past the gate, and its waits block the thread as an unlisted call's do.

## [0.12.1] - 2026-12-04

One fix, for a request that is stopped at its deadline. Nothing to change in
an app: the stubs and the image tag `0.12` stay as they are.

### Fixed

- A request that is stopped at its deadline leaves the thread's memory whole
  wherever the stop lands. PHP cleans up after an exception as if the opcode
  it was thrown at had begun, and one thrown at the VM's interrupt comes
  before that opcode: where it was to store the next part of an interpolated
  string or the next argument of a call, the slot now holds a value that is
  safe to free (`internal/core/interrupt_throw.c`). The same goes for an
  exception that a signal handler throws in a script of `cairo php`.

## [0.12.0] - 2026-12-03

A framework's booted app in fiber mode, and compressed answers. `Cairo\World`
gives each request in flight its own values for the statics and the objects
of an app that keeps its state there, so a thread boots a Laravel app once
and serves its requests side by side. `$http->compress()` has Go compress
what a server answers (zstd, gzip, Brotli). A PDO transaction ends with the
request, the job or the task that began it, and `Context::withoutCancel()` is
for the cleanup that must still reach a server after its request ended. The
fixes of a second review of the C code, of tracing and of the image are in.

**Upgrading from 0.11.** A trace that a request brings is still continued,
but its caller no longer decides whether it is recorded: a server behind
callers it trusts (a mesh) that should follow their sampling decisions sets
`OTEL_TRACES_SAMPLER` (for example `parentbased_traceidratio`) and no
`sample`. A client's `Baggage` header is not taken in. The redirect from
HTTP to HTTPS answers `421 Misdirected Request` for a host that the server
has no certificate for. A transaction that a request leaves open is rolled
back when the request ends, with a line in the log: one that must outlive
its request belongs to a task under `Context::withoutCancel()`. A second PDO
on a persistent connection that another PDO holds gets a connection of its
own. Update the stubs package to `^0.12`, and the image tag to `0.12`.

### Added

- `Cairo\World`: a booted app's own values for the static properties of
  the app's classes, for a framework that keeps an app's state in statics
  (its container, its facades, what its packages remember). A thread that
  runs several booted apps side by side, one for each request in flight,
  gives each a world and runs each request with `$world->run()`: inside,
  every static of every class of the app and its packages is that app's,
  with no list of them, a class that is loaded later included, and it
  keeps what the app sets from one request to the next. `async()` tasks
  run in the world of the code that started them. Needs PHP 8.2.
- `Cairo\World::keep($objects)`: one booted app for all the requests of a
  thread, each in a world, instead of a booted app for each request in
  flight. The thread boots its app once, outside every world, and keeps the
  app's objects: from then on a world has its own values for their
  declared properties too, and starts with what they held, so a request
  finds the app as it was booted (or as the last request of its world left
  it) and sees nothing of the requests beside it. The thread has the app's
  memory once. What every world shares is what is no declared property:
  dynamic properties, what PHP's own collections hold, a function's static
  variables, globals.
- On a thread with worlds, registering a name again for the class it
  stands for is a success: `stream_wrapper_register()`,
  `stream_filter_register()` and `class_alias()`. A package that registers
  once and remembers it in a static does so again in each app's world,
  which starts with that static as declared, and PHP refused the second
  time with a warning (an exception in a framework) or `false`. Another
  class for the name is refused as before.
- `Context::withoutCancel($seconds)`: a child context that does not end
  when its request does, for the cleanup that must still reach a server
  after a request was canceled or passed its deadline (Go's
  `context.WithoutCancel()`, with the time the cleanup may take). That
  time is all that bounds the code under it, so it must be finite.
- `$http->compress()`: Go compresses what the server answers for the
  clients that accept it. An answer made for one request leaves as zstd or
  gzip, by the client's Accept-Encoding; the answer of a route with
  `cache()` is compressed once for each encoding and kept, with Brotli for
  the clients that take it. It covers the routes, the files of `static()`,
  `publicDir()` and `sendfile()`, and a stream piece by piece. A body under
  1024 bytes, a type that is not text-like (an image, an archive),
  server-sent events, a Range request and an answer with
  `Cache-Control: no-transform` leave as they are. `encodings`, `minBytes`,
  `types` and `levels` change the defaults; `encodings: ['zstd', 'br',
  'gzip']` has Brotli for every answer. A strong ETag gets the encoding's
  name, which is taken off `If-None-Match` and `If-Match` before PHP sees
  them. Nothing is compressed unless the server declares it.
- `cairo serve <dir | script.php> --compress`: the same for a folder or a
  plain script.

### Fixed

- Code that catches `Context\DeadlineExceeded` from a wait that ended at
  its request's deadline has its 50 ms to clean up, as code that was
  stopped in a loop has. The interrupt that Go sends at the deadline threw
  the exception a second time at once, into the `catch` or the `finally`
  that had just begun: a cleanup was cut after a few microseconds. A
  fiber now notes when the exception was thrown in it, whatever threw it,
  is told of its deadline once, and is unwound 50 ms after that when it
  goes on.
- A PDO transaction ends with the request that began it (fiber and
  isolated mode). A connection that outlives its request, as the one a
  framework's booted app keeps, could keep a transaction that the request
  left open, by code that threw past the commit or was stopped at its
  deadline: the writes of the requests after it went into that
  transaction, were answered 200 and never committed. Such a transaction
  is now rolled back when its request ends, and the log says so. What
  ends a transaction is what ends the code that began it: for an
  `offload()` job the job, on a thread that runs the jobs of every
  request, and for a task that outlives its request (one under
  `withoutCancel()`) the task. A connection that is back in its
  `Cairo\Pool` is no longer its last request's to roll back.
- `PDO::rollBack()` reaches the database after its request was canceled or
  passed its deadline. It was refused there, like every wait under a
  context that has ended, which cut the connection and left a framework
  counting a transaction that was gone (Laravel then answered 500 to every
  request of that app that used the database).
- A PHP thread frees what it kept in a request's memory for its fibers
  (the values of request-local statics, the lists of fibers, the waits and
  their timers, captured output, the places of an extension that takes
  turns) as the request shuts down, instead of leaving it for PHP to drop
  with the rest. A debug build of PHP no longer reports memory leaks at the
  end of every script of `cairo php` and of every server thread, so a leak
  of an app or an extension stands out there.
- The marks that `nonBlocking()` gives the functions of an extension stay
  listed for the life of the process, so a leak checker finds nothing lost
  when the binary exits.
- The wait for a child of `popen()` that its fiber gave up ends, with a
  warning in the log, on a kernel that has pidfds and no wait through one
  (Linux 5.3), where it went on for the life of the process.
- A server with both `sendfile()` and `publicDir()` sends the file an
  answer names.

### Security

- A persistent PDO connection (`PDO::ATTR_PERSISTENT`) is held by one PDO at
  a time where the requests of a thread, or the tasks of a request, run at
  the same time: a PDO made while another one holds or connects the same
  persistent connection gets a connection of its own, which closes with it,
  and the next PDO made after it is let go gets the persistent one again.
- In isolated and classic mode, a request that waits for a free thread
  keeps its body in the server's budget for request bodies, and a request
  whose client leaves while it waits gives its body back at once.
- Memory safety in the C code: a TLS client's `peer_fingerprint` written
  as a literal in the code is read without a reference count (it is
  shared, and with `opcache.protect_memory` read-only); the exception of a
  deadline names its class with a string the request keeps; a request
  served in C forgets its content type when it ends (PHP 8.3 to 8.5); a
  thread closes its persistent streams and connections before PHP frees
  its globals; and a typed request-local static that a request passed by
  reference stops being that reference's type when the request's values
  are freed.
- Tracing: a trace that a request brings along (its `traceparent`) is
  continued, but whether it is recorded is decided here: with
  `tracing(sample: ...)` by a draw of the server for traces that arrive (and
  by the trace id for those that start here), and with no share every trace
  is recorded. A client's `Baggage` header is no longer taken in, so it is
  not handed on to the services that `Cairo\Grpc\Client` calls.
- The official image is built on Alpine 3.24, the release the static binary
  is built on, with the fixes its packages have at the time of the release.
- The redirect from HTTP to HTTPS (`redirectHttp`) answers only for a host
  that the server has a certificate for (a name of the certificate files,
  or a domain of `autoTls()`), and `421 Misdirected Request` for any other.
- A child of `popen()` whose fiber left its `pclose()` at a deadline is
  waited for through its pidfd, so the wait never takes another child that
  has its number by then.

## [0.11.0] - 2026-12-02

A security release: the fixes from a review of v0.10.0, in every mode.
Request bodies, uploads, paths, headers and cookies reach PHP by PHP's rules
and within php.ini's limits. What one request leaves on its PHP thread (a
session, a time limit, output buffers, a connection with an answer still on
its way, a pool's place, the environment) no longer reaches the next. Every
write to a client and every request has a bound in time, the TLS of PHP's
client streams follows the context's `ssl` options as ext/openssl does, and
`cairo gen` writes no text of a .proto file as code. Upgrade from 0.10 and
older; a few behaviours change, see "Upgrading from 0.10" below.

### Security

- A file field's name in a multipart form could add entries of its own to
  `$_FILES`, with a `tmp_name` the client chose, in isolated and declared
  classic mode and for the Symfony, Laravel and PSR-7 adapters. `$_FILES` and
  a PSR-7 request's files are built by PHP's own rules now, every byte of a
  name encoded, and a name PHP's own handler skips (unpaired brackets, text
  after a closing one) is no upload.
- A PSR-7 request's uploaded files nest as deep as PHP nests a form (64) and
  no deeper: a field name of many thousands of brackets built a tree that
  crashed the process when it was freed.
- A multipart field's value reaches `$_POST` as it came. It was encoded and
  decoded again, which took seven times its size: one large field ended the
  PHP thread with every request it held.
- php.ini's limits on a request hold wherever Go reads the body:
  `post_max_size` (the largest body; it was 32 MiB whatever php.ini said),
  `upload_max_filesize`, `max_file_uploads`, `file_uploads`,
  `max_input_vars`, `max_multipart_body_parts` and `upload_tmp_dir`. A form
  could bring any number of fields, each of which cost the PHP thread
  memory.
- `$http->maxBodies()`: the bytes of request bodies a server holds at once,
  in memory and as uploaded files, 256 MiB by default. Past it a request is
  answered 503. Nothing bounded what clients sent in parallel: 60
  connections took the process from 119 MB to 2.9 GB, and uploads could fill
  the disk. A request gives back what it held once PHP has answered, not
  once its client has read the answer.
- A request body has 60 seconds to arrive on a server with no read timeout.
  A client that sent a head and then nothing held its connection for good.
- Uploaded files are kept in a directory of the server's own (mode 0700),
  not in the shared temporary directory.
- In fiber mode `is_uploaded_file()` and `move_uploaded_file()` take a file
  for an upload only in the request it came with, not in every request of
  the thread.
- A request with a body is neither answered from the response cache nor
  stored there: PHP reads the body, which is no part of the key. `$_POST` is
  filled for POST alone, as PHP fills it.
- A gRPC message nested about as deep as the binary form goes (60 to 63
  messages inside one another) no longer ends the PHP thread that takes it,
  with every request the thread has. What Go wraps a message in on its way
  to PHP counted toward the decoder's limit of 64 levels; the decoder now
  takes those levels on top. The same held for the replies that
  `Cairo\Grpc\Client` receives.
- A gRPC message whose array would take more than about 32 MiB of a PHP
  thread's memory, or whose JSON form nests deeper than PHP decodes (512
  levels), is refused with `RESOURCE_EXHAUSTED` before a thread sees it. A
  message's array has every field of every message in it, so a few hundred
  kilobytes of empty messages could be more than `memory_limit`. The
  replies that `Cairo\Grpc\Client` receives are measured the same way.
- A request that the thread's `memory_limit` has no room for gets a 500 and
  nothing else happens. Decoding it was a fatal error in the thread's loop,
  which ended every request on the thread; on PHP 8.6, past twice the limit,
  and for a script served in C on older versions, it ended the process.
- An event that a PHP thread cannot decode fails what it was for and nothing
  else: its call is answered with an error, or the fiber of its operation
  gets an exception. And a value that failed to decode is no longer freed
  twice.
- Isolated mode ends PHP's session with each request and starts it for the
  next, as PHP-FPM does between requests. PHP has one session for a thread,
  and it stayed open after the request that started it: the next visitor on
  that thread was given the session of the one before. `session.auto_start`
  works, and a save handler stays the thread's, whether server.php sets it
  or the first request that needs it does.
- `session_start()` in fiber mode throws an `Error` that names
  `concurrency('isolated')`. The requests a thread runs side by side there
  would share PHP's one session.
- A seed that an isolated request gives `mt_srand()` ends with it. The next
  requests of the thread drew the rest of its sequence.
- `set_time_limit()` and `ini_set('max_execution_time')` are refused (they
  return false) in fiber and isolated mode. PHP's timer is the thread's: it
  went off during a later request and ended the thread with every request it
  had. A request's time is `Middleware::timeout()` there; classic mode, where PHP
  has one request at a time, keeps PHP's limit.
- In fiber mode an output buffer (`ob_start()`) is its fiber's. PHP has one
  stack of buffers for a thread, so a request that waited with a buffer open
  got the output of the requests that ran meanwhile, and they got none. A
  buffer that a request leaves open ends with the request.
- A fiber that the app makes itself (`new Fiber`) runs with the
  request-local statics and the environment of the request that resumed it.
  It ran with the thread's boot values, and what it wrote there, a
  `putenv()` included, was where every later request started.
- A request-local static that server.php passed by reference before
  registering it (`sort()`, `&$var`) is each request's own: every request
  wrote through the one reference.
- An isolated thread takes its next request once the work a request
  deferred (`Context::defer()`) and the scheduler's own clean-up are done.
  It took one while they ran, with the globals of the request before.
- grpc-go 1.85.0 (from 1.79.1), which has the fixes for the ways a client
  could slow down or stop a gRPC server (GO-2026-6443, GO-2026-6348,
  GO-2026-6441, GO-2026-6061), the OpenTelemetry OTLP exporter 1.47.0
  (GO-2026-6505, GO-2026-4985) and golang.org/x/crypto 0.59.0
  (GO-2026-5932). CI now checks the Go modules against the vulnerability
  database on every pull request and each week (`make vuln`).
- The static binaries and the image have curl 8.23.0 (from 8.11.1, which
  has known flaws, CVE-2025-0665 and CVE-2025-9086 among them). The build
  checks the archives of curl, libzip, ICU, Oniguruma and PostgreSQL
  against their SHA-256, and CI says each week when curl has a newer
  release.
- A PHP thread knows the locale as PHP's first thread does. PHP notes for
  each thread whether the locale is ASCII's and whether a character has one
  byte, and Cairo's threads never set that: `basename()`, `pathinfo()`,
  `tempnam()` and the case functions took one code path or the other by
  what happened to be in memory.
- A classic request whose CGI variables hold a string that every thread
  shares (an empty or one-character value, as a header `X-Flag: 1` gives)
  no longer counts a reference in it. With `opcache.protect_memory=1` that
  write ended the process.
- `$_SERVER['REQUEST_URI']` is the path as the client wrote it, as under
  PHP-FPM, in every mode and in the requests of the Symfony, Laravel and
  PSR-7 adapters. It was the decoded path: an app that printed it got the
  `"` and `<` a browser had encoded, a `%3F` moved where the query began,
  and a framework decoded the path a second time. `Request::path()`,
  `PATH_INFO` and the parameters of a route stay decoded.
- A path with a control character in it (`%00`, `%0D%0A`) is answered with
  400 before any route, file or script sees it.
- A route parameter of one part (`{name}`) never holds a slash, and no
  parameter a part that is `.` or `..`: `/files/..%2Fsecret` reached the
  handler of `/files/{name}` with `../secret`, and a handler that joined the
  parameter to a directory left it. Such a path matches no route now (404),
  as in the routers of the frameworks.
- The redirect of `scripts()` from a directory to its path with a slash
  goes to the directory that was found. A path could spell another host
  before it (`/%2Fother.example%2F..%2Fblog`), and the redirect went there.
- The lookup of `scripts()` reads a path once and asks the disk as deep as
  the directories go. One request with a path of very many parts kept a
  core busy for minutes.
- A cached route's key has the path as the client wrote it. Two spellings
  of a path could give PHP other parameters and still share one cached
  answer.
- `sendfile()` keeps working beside `publicDir()` and `scripts()`: there an
  answer's `X-Sendfile` went to the client as a header, with the file's
  path on the server and no body, and a client's `X-Sendfile-Type` reached
  PHP.
- `X-Accel-Redirect` refuses a name with a `..` part, as nginx does. It was
  resolved, so a name that PHP built below one folder could reach a file of
  another folder of the `sendfile()` directories.
- `static()`, `publicDir()` and `scripts()` send no file whose name says it
  is PHP code: besides `.php` also `.phtml`, `.pht`, `.phar`, `.inc` and a
  `.php` with more behind it (`config.php.bak`, `index.php~`, `page.php5`),
  which is what an editor or a deploy leaves of a script.
- Only the request headers whose names are letters, digits and `-` reach
  PHP, as behind nginx and Apache. PHP has a header as `HTTP_` and its name
  with every other character turned into `_`, so `X_Forwarded_For` and
  `X.Forwarded.For` were the variable of `X-Forwarded-For` and replaced what
  a proxy had set there, or what Cairo sets for `sendfile()`.
- A `Proxy` header never reaches PHP. It was `HTTP_PROXY`, which much code
  takes for the proxy of its own outgoing requests, in `$_SERVER` and, in
  classic mode, in `getenv()`. Nor does a `Host` field that an HTTP/2
  request has beside `:authority`: `HTTP_HOST` is the host that
  `SERVER_NAME` and the response cache have.
- `$_COOKIE` in isolated mode and in a classic route, and the cookies of the
  Symfony, Laravel and PSR-7 requests in every mode, are read by PHP's own
  rules. A cookie's name was URL-decoded, so a name that only decodes to
  `__Host-` or `__Secure-` passed for one, and the last of two cookies with
  one name won; PHP decodes no name and keeps the first. No more than
  `max_input_vars` cookies are read.
- A warning while a request's input is read (more fields than
  `max_input_vars`) is the request's. With an error handler that throws for
  a warning, as Laravel's does, it ended the PHP thread in isolated mode.
- `filter_input()`, `filter_input_array()` and `filter_has_var()` find the
  request's input in isolated mode and in a classic route, where they found
  nothing. `INPUT_SERVER` works in every script of classic mode.
- A write to a client has 60 seconds on a server with no write timeout: a
  piece of a streamed answer, a WebSocket's message, an event of a topic, a
  piece (64 KiB) of a large answer. A client that stopped reading held what
  was written to it for good: the answer's memory, and in isolated and
  classic mode the PHP thread that streamed. `timeouts(write:)` sets
  another time, as before.
- A gRPC stream's reply has 60 seconds to be written. A client that took no
  replies held the handler's send, and after it the call, without end, past
  `maxDuration()` too: the call now ends with `CANCELLED`.
- One gRPC connection has 250 calls open at most, as an HTTP/2 connection
  of Go's own server; the next ones wait in the client. There was no limit.
- gRPC reflection is the app's choice: `$grpc->reflection()`. Every server
  described its services and messages to whoever reached its port.
- A listener of topics (`Response::eventsFrom()`) that is dropped for
  reading too slowly ends cleanly. Its handler returned while its events
  were still being written to the connection, which could crash the
  process.
- A WebSocket client that does not read can no longer stop the topics of
  the process, nor hold `$ws->close()`: a send that waits for room holds no
  lock, and a close waits no longer than its request lasts.
- A WebSocket's text message that is not UTF-8 closes the socket with
  status 1007, as the protocol asks, and never reaches PHP.
- `Response::websocket(maxMessage:)` takes 1 GiB at most. A message of
  2 GiB or more was handed to PHP with a wrong length.
- A route with `streamBody()` whose handler answers before it read the body
  keeps its connection only if the rest arrives within a second, and a
  client that resets such a request can no longer crash the process: the
  body is not read once the request has ended.
- The listener of `redirectHttp()` closes a connection that says nothing
  for 10 seconds. It kept one for as long as its client liked.
- A Mercure hub takes 10,000 subscribers at once unless `limits()` says
  otherwise. It had no limit.
- The TLS that Go does for PHP's streams (`tls://`, `ssl://`, `https://`,
  `stream_socket_enable_crypto()`) follows the context's `ssl` options as
  ext/openssl does. `peer_fingerprint` pins the server's certificate,
  whatever `verify_peer` says: it was dropped without a word, and a pinned
  connection took any certificate. `verify_peer_name` is a check of its
  own, so the name is verified when only `verify_peer` is off. Also
  followed now: `verify_depth`, `SNI_enabled`, `alpn_protocols`,
  `crypto_method`, `min_proto_version`, `max_proto_version`, and
  `capture_peer_cert` and `capture_peer_cert_chain` where PHP has
  ext/openssl. An option that Go's TLS cannot follow (`psk_client_cb`, a
  `security_level` above 1, a name PHP does not know) fails the connection
  with its name instead of being ignored. `Cairo\Net\dial('tls', ...)`
  takes `peer_fingerprint` and the others too, and throws for an option it
  does not have.
- A TLS server that PHP opens in a fiber (`stream_socket_server('tls://...')`,
  also in a script of `cairo php`) speaks TLS: it is ext/openssl's, and its
  waits suspend the fiber. It listened in clear text, with `local_cert` and
  the checks of client certificates dropped. A PHP without ext/openssl
  refuses to open one.
- A connection whose wait ended with its request (a deadline, a context
  that was cancelled) answers nobody else. A stream of PHP's
  (`fsockopen()`, `stream_socket_client()`, a persistent one too, and so a
  connection of mysqlnd or Predis), a socket of ext-sockets where the app
  lists it, and a `Cairo\Net` connection are closed, and their next use
  fails: the answer came late, and whoever used the connection next read it
  as the answer to their own question. A connection of PDO pgsql and of a
  listed extension's library, which was shut already, also drops what had
  arrived by then, which the next query could still read as its answer.
- A persistent stream (`pfsockopen()`, `STREAM_CLIENT_PERSISTENT`) is one
  for all requests of a thread, as under PHP. While a fiber waits in a read
  or a write of it, another fiber's read or write throws a
  `RuntimeException` instead of taking the first one's answer. Two requests
  that open the same one at the same moment each connect first, and the
  thread keeps the first that is ready: PHP freed the stream that was not
  connected yet under the fiber that waited for its connection, which
  could crash the process.
- An operation in Go that panics fails alone, with an error in PHP and the
  panic and its stack in the log. It ended the process.
- `Cairo\Net`: a read takes 16 MiB at most (`read()`, `readExactly()`,
  `readLine()`, `readFrom()`), and `readExactly()` takes memory as the bytes
  arrive. A length that the peer had announced was allocated at once, in
  memory that `memory_limit` does not count. A datagram from a unix socket
  with no name has `''` for its sender: reading one ended the process.
- A lookup that waits inside the C library (a DNS record,
  `getnameinfo()`) is not made once its request has ended while it waited
  for one of the 32 places: it stayed in line, with its memory, behind
  calls that nothing can end.
- `flock()` in a fiber asks again until the lock is free (after 1 ms, then
  2, 4, 8, and every 16 ms) instead of waiting for it on a thread of Go's.
  A wait that its request had given up held that thread and a descriptor of
  the file until the lock came, however long after.
- A command (`popen()`, `proc_open()`) whose fiber left `pclose()` or
  `proc_close()` at a deadline is waited for when it ends. It stayed a
  zombie until the next `popen()`, or for good.
- A request's deadline (`Middleware::timeout()`, a gRPC deadline) stops
  code that never waits also after its client has left. Leaving before the
  deadline ended the request as cancelled, and a loop that never waited ran
  on to its own end with its thread, however long.
- Code in a fiber that the app or a library made itself (`new Fiber`) is
  stopped at the deadline of the request that resumed it, in every mode, a
  script served with no declaration too, and PHP's own `sleep()` and waits
  on a socket end there. It counted as no request's code: a loop or a wait
  in such a fiber held its thread past the deadline.
- Classic mode: `Context::run()` on the script's own stack leaves the
  request's deadline in place when it returns. PHP's waits after it held
  the thread past the deadline.
- A framework's streamed response (`StreamedResponse`, a file response)
  that the deadline stopped in code that catches everything left its output
  capture with the fiber: the streamed responses that the fiber served
  next failed.
- `Cairo\Pool`: a connection taken with `get()` under a context of
  `Context::run()` (`$ctx->withTimeout(2)->run(...)`) goes back to the pool
  when its fiber ends. Nothing gave it back, and its place stayed taken:
  after as many such requests as the pool has connections, every request
  of the thread that asked the pool waited. `Context::defer()` under such
  a context runs at the fiber's end too; it never ran.
- `Cairo\Pool`: the place of a connection is free again however the code
  that had it ends. A request stopped at its deadline in a `with()`
  callback or in the pool's factory, in code that catches everything, kept
  the place for good, and so could one stopped inside the pool's own code:
  the stop no longer lands in a file of Cairo's that is loaded on first use
  (`Cairo\Pool`, `Cairo\Cache`, `RequestLocal`).
- `Cairo\Pool`: a PDO transaction left open is rolled back also when the
  pool has a `$reset` of the app's, which runs after it. The reset ran in
  the rollback's place, so the next request to get the connection was
  inside the transaction. A connection that its reset leaves in a
  transaction is dropped.
- PHP 8.6: an allocation past PHP's hard memory limit (twice
  `memory_limit` by default) ended the whole server, with every request of
  every thread: PHP exits its process there, which under PHP-FPM is one
  request's. It is a fatal error of the PHP thread now, as passing
  `memory_limit` is: the requests of that thread get a 500 and the thread
  starts anew, and in classic mode it is that request's alone.
- `maxRequests()` and `maxMemory()`: only as many replaced threads as the
  pool has threads live on with the requests they still hold. Each of them
  has the app's memory once more, for as long as a client keeps a request
  open on it, and nothing bounded how many there were. A thread that
  reaches its limit beyond that serves on, and is replaced when one of
  them has ended; the log says `php thread not recycled yet`.
- A script served in C (`cairo serve` on a folder or a plain script, or an
  app whose every route is `scripts()`) whose PHP failed after its last
  line (the callback of a buffer that throws, memory that runs out again as
  the page is flushed) was never answered, and its thread took no request
  after it. It is answered with a 500.
- The same scripts: PHP code that runs as the request shuts down (a session
  handler that writes then, a stream wrapper's close) and is the first to
  mention `$_SERVER` built it from the request's data after that was freed,
  where opcache is off.
- `putenv()` in an `offload()` job stayed for every later job of its offload
  thread, whichever request's. A job starts from what the thread set before
  its first one, as a request does.
- A thread that was interrupted (a request past its deadline, the blocking
  detector) at the moment it ended could have the interrupt written into
  memory that it had freed.
- `cairo gen` wrote three free strings of a .proto file into the PHP it
  generates as they were: `option php_namespace` (of the file and of the
  files it imports), a field's `json_name`, and the file's own name. A
  .proto file from somebody else could so put code of its own into the
  generated classes, and with `..` in the namespace have files written
  outside `--out`. A `php_namespace` that is no PHP namespace is refused,
  a `json_name` is written as a quoted key and names the property only
  where PHP can have such a name (the field's own name does otherwise),
  the file's name is cut down to letters, digits and `._-` for its comment,
  and nothing is written outside `--out`, through a link there either.
- gRPC: what a call that a handler made with `Cairo\Grpc\Client` ended with
  went on to the handler's own caller when nothing caught it, with its
  text: the other server's status, or the address that could not be
  reached. It is a `Cairo\Grpc\ClientException` now, which is logged and
  ends the call with INTERNAL, as any exception does that is not a status
  the handler threw. A reply that does not match the proto is described in
  the log only.
- gRPC: a call that failed with a number that is none of gRPC's codes (a
  handler can throw any, and so could the server it called) was counted in
  the metrics under a label of its own, a new series for each number. The
  code label is one of gRPC's seventeen, and such a call ends with UNKNOWN.

**Upgrading from 0.10.** Bodies and uploads follow php.ini now, and PHP's defaults
are lower than Cairo's were: 8 MiB a body (`post_max_size`) and 2 MiB a file
(`upload_max_filesize`). Raise them in php.ini (`cairo serve --php-ini`) for
an app that takes more. `set_time_limit()` no longer changes anything in
fiber and isolated mode: use `Middleware::timeout()`. In isolated mode a
session ends with its request, so a handler calls `session_start()` in each
request that uses one (or php.ini has `session.auto_start`).
`$_SERVER['REQUEST_URI']` is no longer decoded: code that compared it with
a decoded path uses `Request::path()` or `PATH_INFO`, or decodes it
(`rawurldecode()`), as under PHP-FPM. A route that took a path in a
one-part parameter through `%2F` declares the parameter as the rest of the
path (`{name...}`). A request header with `_` or another character that is
no letter, digit or `-` in its name no longer reaches PHP: a client that
sent `X_Token` sends `X-Token`. A cookie's name is not URL-decoded and a
`+` in its value stays a plus sign, as under PHP-FPM. A gRPC server
answers reflection (grpcurl, Postman) only with `$grpc->reflection()` in its
declaration. A WebSocket handler that asked for messages of more than 1 GiB
(`maxMessage:`) throws. A TLS stream whose context has `verify_peer` off
still verifies the server's name, as under PHP: turn `verify_peer_name` off
as well where that is meant. A context with an `ssl` option that Cairo's
TLS cannot follow no longer connects, and the error names the option. A
stream, a socket of ext-sockets or a `Cairo\Net` connection whose read or
write ended at the request's deadline (or a `withTimeout()`) is closed:
code that caught the exception and went on with it opens a new one, or
uses the connection's own timeout (`stream_set_timeout()`, `setTimeout()`).
`Cairo\Net` reads of more than 16 MiB are made in pieces. Code that never
waits is stopped at its request's deadline also when the client has left,
and in a fiber that the app made itself (`new Fiber`), where `sleep()` and
a read from a socket now throw `Context\DeadlineExceeded` there. A pool's
connection that `get()` gave under `Context::run()` stays the fiber's after
`run()` returns, and what `Context::defer()` registered there runs when the
fiber ends; once such a context has ended (a `withTimeout()` that ran out)
the fiber's next `get()` returns a new connection. A pool's `$reset` no
longer sees an open transaction: it is rolled back first. A thread past
`maxRequests()` or `maxMemory()` serves on while as many threads as the
pool has are still finishing the requests they held when they were replaced.
A gRPC handler that let the status of a call it made with `Cairo\Grpc\Client`
go on to its own caller (a gateway) catches `Cairo\Grpc\ClientException` and
throws a `Cairo\Grpc\Exception` with the code and the text its caller may
read; code that catches `Cairo\Grpc\Exception` catches it as before.
`cairo gen` refuses an `option php_namespace` that is no PHP namespace.
Update the stubs package to `^0.11`, and the image tag to `0.11`.

## [0.10.0] - 2026-12-01

More waits suspend only their fiber, with nothing declared: the lookups
that wait inside the C library (a DNS record, the name of an address),
`mail()` and `pclose()`, and a System V semaphore or message queue. A listed
extension can have a limit on how many fibers of a thread are inside it at
once.

**Upgrading from 0.9.** PHP's end of a `popen()` pipe is close-on-exec now:
a process that PHP starts later no longer inherits it (with the C library's
`popen()` every later child did). A command that is handed a pipe on purpose,
through `proc_open()`'s descriptors, gets it as before. `pdo:oci` listed with
`concurrent: true` lets 16 fibers of a thread in at once unless the app names
another `max:`. Update the stubs package to `^0.10`, and the image tag to
`0.10`.

### Added

- `$app->nonBlocking([...], concurrent: true, max: 16)`: a limit on how many
  fibers of a thread are inside a listed extension at once. The next one
  waits on its fiber for a place. `pdo:oci` has a limit of 16 unless the
  app names another: Oracle's client ends the process when more than 21
  statements are under way on one thread.

### Fixed

- The waits inside the C library suspend only their fiber, with nothing
  declared: a DNS record (`dns_get_record()`, `checkdnsrr()`, `getmxrr()`),
  the name of an address (`gethostbyaddr()`). A thread of Go's makes the C
  library's own call meanwhile, so the resolver, its configuration and
  every record type stay as they are. `mail()` and `pclose()` wait for
  their child on the fiber: `popen()` and `pclose()` are Cairo's own pair,
  which starts the shell as the C library's does and keeps the child's pid,
  and its pipe is close-on-exec, so no other child of the process holds it
  open. A System V semaphore (`sem_acquire()`) and message
  queue (`msg_receive()`, `msg_send()`) are asked for again from the fiber
  until they are free, as a record lock is.
- A PDO connection or statement that waits when it goes (PDO ODBC, Firebird
  and OCI say goodbye to their server, SQL Server frees a statement there)
  no longer holds the thread where the app lists the driver
  (`'pdo:odbc'`): PDO's classes are every driver's, so such an object is
  now under the entry of its connection's driver, as a call of its methods
  is. Listing all of `'PDO'` for it is no longer needed. An entry that
  takes turns is entered for the goodbye too.
- The static build (`scripts/build-static.sh`, `make static`) and
  `scripts/build-php.sh` ask a download server again, up to five times,
  when it answers with an error: one failed download of a source archive
  no longer fails the whole build.

## [0.9.0] - 2026-11-30

Waits that Cairo had no hook of its own for now suspend only their fiber:
`stream_select()`, a child process and its pipes, a file lock, and any C
extension that opens its own sockets, once the app lists it with
`$app->nonBlocking()`. The docs say for each extension which of the two
levels it can take
([Which level each extension can take](https://github.com/cairophp/docs/blob/main/extension-levels.md)).
An HTTP server now has timeouts against slow clients, and `static()` serves
what `publicDir()` serves and no more.

**Upgrading from 0.8.** `$http->static()` no longer serves PHP source,
hidden files (`.env`, `.git/config`), directory listings or anything outside
its directory: keep only public files there. A client that takes more than
10 s to send a request's head, or that stays idle for 2 minutes between
requests, is cut: `timeouts()` has `header` and `idle` for other values, and
0 is no limit. In fiber and isolated mode, what a request sets with
`putenv()` ends with that request: set what every request needs in
`server.php`. A child process, `stream_select()` and `flock()` no longer hold
the thread, so other requests of the thread run during them; to have them
block as before, `$app->hooks(Hook::ALL & ~Hook::EXTENSIONS)`. Update the
stubs package to `^0.9`, and the image tag to `0.9`.

### Added

- Waits that Cairo had no hook for suspend only their fiber. With nothing
  declared: `stream_select()`, the pipes and the exit of a child process
  (`proc_open()`, `shell_exec()`, `exec()`, `system()`, `passthru()`,
  `proc_close()`), `stream_socket_accept()`, and `flock()`, `fsync()` and
  `fdatasync()` (Go waits for a lock that is held). And any C extension
  that opens its own sockets, once the app lists it:
  `$app->nonBlocking(['memcached', 'sockets'])`, a PDO driver as
  `'pdo:dblib'`, from its connect on; a class of the app that extends a
  class of a listed extension is covered with it. The fibers of a thread take
  turns in a listed extension, which needs no knowledge of it;
  `concurrent: true` lets them in together, each on a connection of its
  own. The calls keep what the blocking ones do (a socket's own timeout,
  whole sends, `MSG_WAITALL`), and a record lock (`fcntl()`, `lockf()`)
  that is held is asked for again on the fiber until it is free. An
  extension loaded from a shared library counts like one that is built in:
  with PHP 8.3 and 8.4 Cairo loads it without `RTLD_DEEPBIND`, as PHP 8.5
  does, because a library bound that way calls past the binary. A function
  that an entry names (`'sockets:socket_read'`) follows that entry and not
  its extension's, whichever was listed first, so an extension can take
  turns with one function of it concurrent. New flag `Hook::EXTENSIONS`.
- `detectBlocking()` names the PHP function and the extension behind a call
  that held the thread, besides the stack it logged before.
- A warning in the log when two fibers of a thread wait on one connection of
  an extension that is listed with `concurrent: true`, with the function
  that did: such a connection needs calls that take turns.

### Security

- An HTTP server cuts a connection whose client takes more than 10 s to send
  a request's head, or that stays idle for 2 minutes between requests:
  before, a client could hold a connection forever (slowloris). Both are new
  arguments of `timeouts()` (`header`, `idle`; 0 is no limit). A gRPC
  connection with no call in flight for 2 minutes gets a GOAWAY.

- `$http->static()` serves its files by the rules of `publicDir()`: no PHP
  source, no hidden file (`.env`, `.git/config`), no directory listing, and
  nothing outside its directory, symlinks included. Before, it served all of
  these. A directory is still served by its `index.html`.

### Fixed

- Reading and writing a stream that a listed extension hands to PHP (the
  output of `ssh2_exec()`) with `fread()`, `fgets()`, `fwrite()`,
  `stream_get_contents()` or `file_put_contents()` suspends the fiber where
  the extension is listed with `concurrent: true`. Before, it held the
  thread at every level: those functions are PHP's, not the extension's.
  Where the extension takes turns it still does.
- An object of a listed extension that waits when it goes (a connection of
  ext-amqp that says goodbye to its broker) suspends its fiber. Before, its
  wait held the thread: the object goes at an `unset()` or at the end of a
  function, where no function of the extension is running. In an extension
  that takes turns the object waits for its turn first. An object that the
  garbage collector frees still waits with the thread.
- A descriptor that one fiber closes while another waits on it (a stream of
  a connection that fibers share, when its client gives it up after a failed
  read; a pipe of a child process; a socket of ext-sockets that is listed):
  the wait ends at once, and what belongs to the descriptor is freed only
  after that fiber has left its call. Before, the fiber woke at its timeout
  or never, in memory that was freed, which could end the process. A fiber
  that waits inside a library for the library's own connection is not woken:
  an extension that is not written for calls that overlap on one connection
  still cannot share it at `concurrent: true`.
- A fiber that is woken for a socket and finds that another fiber of the
  thread took what came waits again in its fiber. Before, it waited in PHP's
  own read, with the whole thread, for the stream's timeout.
- `publicDir()` serves a top-level `.well-known` directory (security.txt,
  ACME challenges, app links) instead of handing it to the app.
- In fiber and isolated mode, what a request sets with `putenv()` is that
  request's only, as in classic mode and under PHP-FPM: before, it stayed
  for the next requests on the thread, and in fiber mode the requests that
  ran beside it saw it too. What `server.php` (or an app's boot before the
  first request) sets is where every request starts.

## [0.8.1] - 2026-11-28

The server turns opcache's JIT on by default where PHP has it built in:
Laravel through Octane in isolated mode is 12% faster and a real request 5 to
12% faster, for 11 to 24 MB more memory per process.

**Upgrading from 0.8.0.** Nothing to change. To keep the JIT off, set
`opcache.jit = disable` in your `php.ini`; an extension that replaces
`zend_execute_ex()` (some profilers) makes opcache turn it off and log a
warning, which that setting quiets.

### Changed

- Releases can be made from the Actions page: the `release` workflow, run on
  `main` with a version, tags the head of `main` itself, and every release
  now publishes the stubs to `cairophp/stubs` too.
- The server turns opcache's JIT on by default where PHP has it built in
  (`opcache.jit=tracing`, `opcache.jit_buffer_size=64M`; PHP 8.4 and later
  leave it off): Laravel through Octane in isolated mode +12%, a real GET
  +5 to 12%, for 11 to 24 MB more memory. A `php.ini` that sets either keeps
  its own value. The static binary before PHP 8.5 has no JIT, and `cairo php`
  is unchanged.
- A binary that loads extensions (the native images, `-gnu` and native
  builds) looks for libpq once after PHP's startup instead of on every
  `poll()` of a PHP thread while no `pdo_pgsql` is loaded: about 2% of the CPU
  of a MySQL app in isolated mode, by profile.

### Fixed

- A PHP thread that starts after `server.php` changed on disk (one that a
  fatal error ended, an offload thread, or a thread still booting when
  `--watch` saw the change) no longer fails with "built a different server
  declaration" and restarts in a loop until the server stops: it ends
  quietly and the process starts anew in place with the new declaration, as
  `--watch` does. The servers listen once every PHP thread has read the code,
  and `--watch` compares with the files as they were before PHP read them,
  so a change made while the server starts is not missed.

## [0.8.0] - 2026-11-28

PostgreSQL now goes through PHP's own `pdo_pgsql` on libpq, with its waits
suspending only the fiber, and isolated and classic mode hand a thread its
next request as it answers the last one. Real requests that make two
PostgreSQL queries are 33% faster in fiber mode and 47% faster in isolated
mode.

**Upgrading from 0.7.** A pgsql DSN with `cairo_pool=N` no longer pools
connections across threads: drop the option and use `Cairo\Pool` or a pooler
such as PgBouncer. A deadline or a cancel in the middle of a PostgreSQL query
now closes that connection, so the next query on it fails: open a new one.
The slow request log counts PostgreSQL's waits under `socket`, no longer
`sql`. In isolated mode, under load every thread stays busy, so on a small
machine fewer threads give a lower p99 (see
[Isolated mode](https://github.com/cairophp/docs/blob/main/isolated-mode.md)).
Update the stubs package to `^0.8`, and the image tag to `0.8`.

### Changed

- PDO pgsql is now PHP's own `pdo_pgsql`, on libpq, in every binary and
  image, instead of Cairo's Go driver. Its waits for the server (queries,
  connects, `COPY`, large objects, `getNotify()` with a timeout) suspend only
  the fiber, and a new connection runs each statement in one round trip
  (`PDO::PGSQL_ATTR_DISABLE_PREPARES` is on unless the connection's options
  set it). Real requests that make two queries: +33% in fiber mode, +47% in
  isolated mode. Everything `pdo_pgsql` does is there, with PHP's own
  behaviour and error messages. A deadline or a cancel in the middle of a
  query ends it at once and closes that connection.
- Isolated and classic mode hand a request thread its next request as it
  answers the last one: requests wait for a free thread in one queue that the
  threads read themselves, instead of in Go.
- In isolated mode, the Symfony, Laravel and PSR-7 adapters make their request
  from the values Cairo already built for PHP's superglobals instead of
  building them a second time.

### Removed

- `cairo_pool=N` in a pgsql DSN (the pool of server connections shared by
  every thread), which belonged to Cairo's Go driver. Use `Cairo\Pool`, or a
  pooler such as PgBouncer.
- The `sql` kind of the slow request log: PDO pgsql's waits are now counted
  under `socket`, with PDO MySQL's.

### Fixed

- `TestHardDeadlineStopsPHP` no longer fails when `/spin-catch` or
  `/spin-async` starts behind `/spin` on the one thread, after its deadline:
  each is checked again on its own.

## [0.7.0] - 2026-11-27

Cairo now ships for every PHP it supports, 8.3 to 8.6, and an app can add
the extensions it needs. Each release has a binary and an image per PHP,
with PHP 8.6 as the default. There are three ways to add extensions: a
native image on the official `php` image, where `docker-php-ext-install` and
`pecl install` work as usual; a glibc binary that loads extensions built
with `phpize` against its kit; and a static binary of your own with more
extensions built in.

**Upgrading from 0.6.** No API changed. The default binary and the plain
image tags (`0.7`, `latest`) have PHP 8.6, where 0.6 had PHP 8.5: to stay on
8.5, use `cairo-php8.5-linux-amd64`, `CAIRO_PHP=8.5` with `install.sh`, or
the image `0.7-php8.5`. Update the stubs package to `^0.7`, and the image tag
to `0.7`.

### Added

- Native images, `ghcr.io/cairophp/cairo:0.7-php8.6-trixie` and so on for
  each PHP (`trixie` alone for the newest): Cairo built against the official
  `php` image's own thread-safe PHP, so an app adds the extensions it needs
  with that image's `docker-php-ext-install`, `pecl install` or
  `install-php-extensions`, and Cairo loads them.
- A static binary with more extensions built in: `Dockerfile.static` takes
  PHP's own extensions that are off by default and PECL packages
  (`EXTRA_EXTENSIONS`, `PECL_EXTENSIONS`, and `APK_PACKAGES` for the static
  libraries one needs). A static binary cannot load extensions at run time.
- A static binary for glibc that loads extensions, `cairo-php8.6-linux-amd64-gnu`
  and so on for each PHP and architecture (`cairo-linux-amd64-gnu` for the
  newest), built with `Dockerfile.gnu`: everything but glibc is linked in,
  and it runs where glibc is 2.36 or newer. Its kit,
  `cairo-php8.6-linux-amd64-gnu-dev.tar.gz`, has that PHP's headers,
  `php-config` and `phpize`, so `phpize && ./configure && make install`
  builds an extension for it. `CAIRO_LIBC=gnu` makes `install.sh` install
  both.
- A release binary and an image for each PHP that Cairo supports: 8.3, 8.4,
  8.5 and 8.6. The binaries are `cairo-php8.4-linux-amd64` and so on, and
  the images `ghcr.io/cairophp/cairo:0.7-php8.4` (also `x.y.z-php8.4` and
  `php8.4`, the newest release with that PHP). The default binary
  (`cairo-linux-amd64`) and the plain image tags (`x.y.z`, `x.y`, `latest`)
  have the newest PHP. `CAIRO_PHP=8.4` makes `install.sh` install that one.
  With PHP 8.3 a server cannot see opcache's restart coming and the threads
  of a reload do not use opcache, as with any Cairo built on 8.3.
- The static binaries with PHP 8.3 and 8.4 have opcache built in, with
  static-php-cli's patches, without its JIT. Before, a static build with a
  PHP older than 8.5 had no opcache.

### Changed

- The default binary and image have PHP 8.6 (they had 8.5).
- `make php` and the Dockerfile build PHP 8.6.0 (they built 8.3.27).

### Fixed

- A stop signal that came just as `cairo serve` began to answer could end the
  process at once, without `--drain`, the grace time or the last spans: the
  signals are now taken before the first server starts.
- `make build` after switching to another PHP (`PHP_PREFIX`) could link code
  compiled against the old PHP's headers from Go's build cache, and fail to
  link or crash at start. The PHP version is now part of the cache key.
- With PHP 8.6.0 and no `error_reporting` in php.ini, every error inside a
  fiber was silenced (PHP 8.6.0 starts a fiber with php.ini's value, which is
  then 0), so a request handler's warnings and fatal errors were neither
  shown nor logged. Cairo now makes `E_ALL` the default, as it is in PHP.

## [0.6.0] - 2026-11-26

Cairo now does what other PHP servers do, in one binary.
It serves a folder of scripts (WordPress) as PHP-FPM does, with no
declaration and as fast: `cairo serve public/`. It streams answers and
serves WebSockets, topics and a Mercure hub, speaks HTTPS and HTTP/2 with
certificates from Let's Encrypt, and reloads the code of a running server
with `--watch` or a signal. It has metrics, health probes and OpenTelemetry
traces, and PHP's command line in the binary (`cairo php`, with the fiber
scheduler and signals). There is also an official image and a runtime for
Symfony (`cairophp/symfony-runtime`).

**Upgrading from 0.5.** No API was removed. A few changes can reach
existing code:

- **A declared classic app whose every route is `scripts()`.** server.php
  runs only when a thread starts. What it sets in PHP (`ini_set()`,
  constants, functions) no longer reaches the scripts: put it in php.ini or
  an `auto_prepend_file`.
- **Classic scripts.** Cookie names follow PHP's rules (`a.b` is
  `$_COOKIE['a_b']`), and PHP's own waits hold the thread, as under PHP-FPM.
- **`putenv()`.** It changes the request's environment, no longer the
  process's.
- **The released binaries and the image.** They contain the Mercure hub,
  which is AGPL-3.0. Build with `TAGS=nomercure` for a binary without it.
- **Building from source.** It needs Go 1.27.

Update the stubs package to `^0.6`, and the image tag to `0.6`.

### Added

- `cairo serve` on a folder, or on a PHP file that declares no `Cairo\App`,
  serves it in classic mode as nginx and PHP-FPM do, with no server.php:
  a folder is the document root, a plain file is the front controller.
  Cairo tells a declaration with PHP's tokenizer and never runs the file to
  find out. `--listen`, `--threads` and `--timeout` set what a declaration
  would (without `--timeout`, php.ini's `max_execution_time` is the
  deadline), and each request runs only its script.
- Classic mode, for apps that are a set of PHP scripts (WordPress, Drupal,
  a folder of `.php` files): `App::concurrency('classic')` gives every
  request a PHP request of its own, as PHP-FPM does, on the same PHP thread,
  and `$http->scripts($dir)` maps each request to a script under `$dir` as
  nginx's `try_files` does (the first `.php` part of the path with the rest
  as `PATH_INFO`, a directory's `index.php`, else the root `index.php`),
  with Go serving the other files. Scripts run in the global scope with
  `auto_prepend_file`, `exit()` and shutdown functions as under PHP-FPM, and
  get `php://input`. WordPress 6.8 installs and runs on it. See
  `examples/classic`.
- `Cairo\App::serve()`: a file that `cairo serve` runs can serve its App
  itself instead of returning it, as a framework's runner does, and may end
  with `exit(0)` afterwards. The package `cairophp/symfony-runtime` uses it
  to serve a Symfony app through its own front controller, with no
  `server.php`: `cairo serve public/index.php`. See `examples/serve`.
- PSR-15 apps built on laminas-diactoros (Mezzio), slim/psr7 or
  php-http/discovery's factories get their PSR-7 requests from those, as
  they did from nyholm/psr7 and guzzlehttp/psr7.
- Reloading the code of a running server. `cairo serve --watch` looks at the
  files of the app (`*.php`, `*.twig`, `*.yaml`, `*.yml`, `.env*` and
  `composer.lock` under the server file's directory, or under each
  `--watch-path`; not `vendor`, `node_modules`, `storage`, `var`) and gives
  the server the new code when one changes, and `kill -USR1 <pid>` does the
  same once, for a deploy. No request is refused or fails: each PHP thread is
  replaced by one that has read the code anew, as a recycled thread is, and
  finishes the requests it holds with the code they began with. The first
  new thread is tried alone, so code that does not start (a parse error, an
  exception in `server.php`) replaces nothing and the server runs on. What
  `server.php` declares (servers, routes, settings) is built once per
  process: when that changes, or a `.env` file does, `--watch` starts the process anew in place, and the signal
  refuses another declaration and says so. A reload that fills opcache ends
  in such a restart too (with a PHP older than 8.4, which cannot tell of it,
  the threads of a reload compile for themselves and leave opcache alone).
  The watcher looks at the files' times every 250 ms instead of using the
  kernel's file events, so it needs no dependency and works in a directory
  shared with a container. See `examples/reload`.
- The Mercure hub. `$http->mercure()` makes a server the hub of the
  [Mercure](https://mercure.rocks) protocol at `/.well-known/mercure`: Go
  serves every subscriber, so a subscriber holds no PHP thread, fiber or
  memory, and `mercure_publish()` publishes from PHP with one call. Tokens
  (`issuer()`), anonymous subscribers, private updates, history in a file
  (`history()`), the subscription API and clients from before Mercure 1.0
  (`compatibility(8)`) are there. **The hub is the Mercure.rocks hub, which is AGPL-3.0, not
  Apache-2.0**: the released binaries and the official image contain it, and
  the build tag `nomercure` gives a binary without it (`make build
  TAGS=nomercure`). See `third_party/NOTICES` and `examples/mercure`.
- Streamed answers. `Response::stream(fn (Stream $out) => ...)` sends the
  head and then every `$out->write()` while the handler runs, and
  `Response::events(fn (Events $events) => ...)` is Server-Sent Events on
  top of it. Each stream is a fiber: a PHP thread holds as many as it has
  clients, a slow client holds back only its own handler, and the handler
  learns that its client left (`Context\Canceled`). `->noTimeout()` takes a
  route out of `Middleware::timeout()`, and the server's write timeout
  bounds each write of a stream instead of the whole answer. A server that
  stops ends its streams at their next write, in the same way, instead of
  waiting for them until its grace time is over.
- In isolated mode `echo`, `header()` and `flush()` are the answer, as under
  any PHP server: `flush()` sends what was written so far,
  `headers_send(103)` sends Early Hints and `fastcgi_finish_request()` ends
  the answer while the handler works on.
- `Request::earlyHints()`: 103 Early Hints from a handler.
- `$http->sendfile($dir)`: an answer names a file and Go sends it, with
  ranges and `If-Modified-Since`, while the PHP thread is free.
  `Response::file($path)` names one, and so do the headers `X-Sendfile`
  and, under a prefix, `X-Accel-Redirect`, as code written for Apache or
  nginx sets them. A path cannot leave the directory.
- `->streamBody()` on a route and `Request::read()`: the handler reads the
  request's body in pieces while the client sends it, so an upload is never
  in memory and a handler can answer while its client still sends (full
  duplex, on HTTP/1 too).
- Symfony's and Laravel's streamed responses (`StreamedResponse`,
  `response()->stream()`, `eventStream()`, downloads) are sent while they
  are made instead of being collected first, and a PSR-7 body of unknown
  size or above 1 MiB is sent in pieces. See `examples/streaming`.
- WebSockets. `Response::websocket(fn (WebSocket $ws) => ...)` makes the
  request's connection a WebSocket and runs the function with it in the
  request's fiber: `$ws->receive()`, `$ws->send()`, `$ws->close()`. The
  route's handler runs first, so it can answer 401 instead, and a page of
  another site is refused unless its origin is named. One PHP thread holds
  as many sockets as it has clients; a slow client holds back only its own
  handler; Go pings the clients and drops one that does not answer. A
  server that stops tells its clients to go away (status 1001).
- Topics. `Topic::publish($topic, $data)` is one call, and Go sends the
  message to every client that listens: the WebSockets that called
  `$ws->subscribe()`, and the Server-Sent Events clients of
  `Response::eventsFrom($topics)`, which hold no PHP memory and no fiber
  while they listen. A client that does not keep up is dropped instead of
  holding the others back. The topics are the process's own and keep
  nothing. See `examples/websocket`.
- HTTPS and HTTP/2 on the HTTP server, so that Cairo needs no proxy in front
  of it. `$http->tls($certFile, $keyFile)` serves a certificate from two PEM
  files and reads them again when they change. `$http->autoTls($domains,
  $cacheDir)` gets and renews certificates from Let's Encrypt, or from
  another ACME authority. Clients that ask for HTTP/2 get it, TLS 1.2 is the
  oldest version accepted, and `$http->redirectHttp()` adds a plain listener
  that sends its requests to the HTTPS one.
- `$http->h2c()`: HTTP/2 without TLS, for a load balancer that speaks it to
  its backends.
- `$grpc->tls($certFile, $keyFile)`: gRPC over TLS.
- `Request::protocol()` and `Request::secure()`.
- An official image, `ghcr.io/cairophp/cairo`, for amd64 and arm64: the
  release's static binary on Alpine, running as the user `cairo`. The release
  workflow publishes it with every release, tagged `x.y.z`, `x.y` and
  `latest`.
- Observability. `$http->metrics()` serves the process's metrics in
  Prometheus' format: every HTTP request and gRPC call by route and status
  with its duration (`cairo_http_request_duration_seconds`,
  `cairo_grpc_call_duration_seconds`), the PHP threads (`cairo_php_*`), the
  Go runtime and the process. `$http->health()` answers liveness and
  readiness probes without PHP, and `cairo serve --drain 5s` keeps serving
  for that long after a stop signal while the readiness probe answers 503.
  `$app->tracing()` traces every request and gRPC call with OpenTelemetry,
  continues the trace a request arrives in, sends the spans with OTLP over
  HTTP, and gives PHP the span to pass on (`$ctx->value('traceparent')`, and
  the `traceparent` header); calls through `Cairo\Grpc\Client` carry it by
  themselves. Nothing is measured or traced unless `server.php` asks for
  it. See `examples/observability`.
- `install.sh`, which installs the release binary for the machine it runs
  on after checking it against `SHA256SUMS`.
- `SECURITY.md`: how to report a vulnerability, and which versions get fixes.
- `cairo php`: PHP's command line in the binary, for `artisan`, `bin/console`,
  Composer and any script, with no PHP installed next to Cairo. It runs a
  file, code (`-r`) or standard input with the SAPI `cli`, `$argv`, `STDIN`,
  `STDOUT` and `STDERR`, PHP's exit status and the options `-d`, `-c`, `-n`,
  `-l`, `-i`, `-m`, `-v`, `--ini` and `--ri`. The same extensions as the server
  are there, Cairo's PDO pgsql driver included. `PHP_BINARY` is the binary,
  which runs a script when it is given PHP's arguments, so that PHP code can
  start PHP again; under the name `php` (a link, which the official image
  has) it is the command line as well. Not there: the interactive shell
  (`-a`) and the built-in web server (`-S`).
- A script of `cairo php` runs under Cairo's fiber scheduler, as a request
  handler does. `async()`, `await()`, channels, `select()`, contexts with a
  timeout and Cairo's clients work in it, and a wait in PHP's own functions
  (`sleep()`, PDO, curl, streams) suspends only its fiber: 50 fibers that
  each sleep a second, or 20 that each run a query of a second, take a
  second together. A script that runs one fiber at a time waits as it does
  under PHP and costs what it did. `CAIRO_SCHEDULER=off` runs a script
  outside the scheduler, for a program that has an event loop of its own for
  fibers (amphp, Revolt).
- Signals in the scripts of `cairo php`, with PHP's own `pcntl`: a script's
  handlers (`pcntl_signal()`, `pcntl_async_signals()`, `pcntl_alarm()`) run
  when a signal arrives, so a queue worker stops after the job in hand and
  gives its jobs a time limit, and Laravel's `octane:start` and Symfony's
  console signals work. Go receives the signal and brings it to the script:
  a script with one fiber is interrupted as under PHP (`sleep()` returns
  early), and with several the handler runs inside a fiber, at once, while
  the others wait. There a handler may not wait itself, as PHP lets no
  fiber switch inside one: it hands the signal to a fiber
  (`Channel::trySend()`). `pcntl_fork()` and the functions that wait for a
  signal are left out, and a server has none of pcntl.
- `CAIRO_PHP_CLI=/path/to/php` hands `cairo php` commands to that PHP
  instead of running them in the binary, for a command that needs what an
  ordinary PHP has and Cairo's does not (`pcntl_fork()`, an extension of
  your own).

### Changed

- A folder or plain script served with no declaration runs each request as
  PHP's own request, as PHP-FPM does, with none of Cairo's PHP around the
  script: PHP reads the cookies and parses the forms and uploads itself, and
  `fastcgi_finish_request()` and `headers_send()` are C functions. A real
  GET went from 3,987 to 4,965 req/s, level with PHP-FPM (4,980), and hello
  +43%. Cookie names follow PHP's rules there (`a.b` is `$_COOKIE['a_b']`).
- A declared classic app whose every route is `scripts()` is served as a
  folder with no declaration is: each request is PHP's own request, with no
  Cairo PHP around the script, and server.php runs only when a thread
  starts, never before a request. What server.php sets in PHP (`ini_set()`,
  constants, functions, files it requires) no longer reaches the scripts:
  put it in php.ini or in an `auto_prepend_file`, as under PHP-FPM. Its
  middleware and other Go settings apply as before. A real GET went from
  3,236 to 4,997 req/s, level with the same folder served with no
  declaration (5,013), and hello from 8,572 to 21,402. Cookie names follow
  PHP's rules there too. An app with other routes beside `scripts()` is
  served as before.
- A classic script under `scripts()` gets `PHP_AUTH_USER` and `PHP_AUTH_PW`
  (or `PHP_AUTH_DIGEST`) from the `Authorization` header, as PHP's own
  request does.
- `putenv()` changes the PHP request's own environment, which `getenv()`
  reads first, and never the process's: in classic mode each request's, in
  isolated and fiber mode the thread's. PHP's `putenv()` wrote the
  process's environment while other threads read it, which crashed the
  process within seconds when many classic requests called it (Laravel's
  `.env` loader does, 47 times a request), and let one request see what
  another set. C libraries that read the environment themselves do not see
  a `putenv()`.
- A classic script's environment functions work as under PHP-FPM: its CGI
  variables (`REQUEST_METHOD`, `HTTP_HOST` and the other headers,
  `SCRIPT_FILENAME`, ...) are in `getenv()`, ahead of what `putenv()` set,
  and in `getenv()` with no name and `$_ENV`. A script that changes
  `$_SERVER` does not change them, and `getenv($name, true)` skips them.
- Classic mode is faster: a request on the classic example's real page (two
  MySQL queries) went from 2,566 to 5,383 requests a second. A classic
  request runs on its thread's own stack instead of a fiber; its thread
  reads the environment once, keeps what Go tells it at start, checks a
  declaration of `scripts()` routes only once, and PHP no longer copies the
  environment into `$_SERVER` at each request only for Cairo to take it out
  again (`$_SERVER` is the same). In a classic script PHP's
  own waits (PDO, curl, `sleep()`) hold the thread, as under PHP-FPM; a
  request's deadline still ends a wait on a socket (PDO MySQL, streams) and
  a sleep, but no longer a curl transfer or a PostgreSQL query.
  `Cairo\async()` and the rest of the concurrency API work as before.
- In isolated mode `$_SERVER` keeps what the app put there as its thread
  started, under the request's own keys. Before, it had the request's keys
  only, and Symfony's `APP_ENV` or a variable of `.env` was gone from it
  after the first request. The process's environment stays out of it, as
  before (`getenv()` has it).
- `cairo serve --watch` with no `--watch-path` looks at the directory above
  the server file when that one has the `composer.json` and the server
  file's does not, as for `public/index.php`.
- Cairo is built with Go 1.27 (it was 1.24), and building it from source
  needs Go 1.27. With it come the defaults of Go 1.25 to 1.27. The one an
  operator may notice: in a container with a CPU limit, Go now counts the
  CPUs of the limit and no longer those of the machine. Under a limit of
  one CPU, the count that Go 1.24 arrives at on a machine with 64 CPUs
  served 11% fewer requests. The PHP threads are counted as before:
  `$app->threads()`, or one for each CPU of the machine. `GOMAXPROCS`
  still overrides Go's count. The static binary is built on Alpine 3.24
  (it was 3.21).
- In isolated mode a thread that answers gets its next request sooner: the
  goroutine that takes the answer gives the thread to the next request at
  once, and that request's event is ready before it waits. A plain PHP
  request with two MySQL queries serves 6.5% more requests a second, a
  hello world 10% more.

### Fixed

- A reload (`--watch`, SIGUSR1) serves the new code when php.ini has
  `opcache.validate_timestamps=0`, as production setups often do. opcache
  keeps no time for a file it compiles with that setting, so the new threads
  that a reload starts could not tell an old file from a new one and ran
  the old code, in every concurrency mode. Now, where php.ini turns the
  check off, each PHP thread turns it on with an `opcache.revalidate_freq`
  of ten years: opcache records the time of each file and compares it only
  on the threads of a reload, so without one it still never looks at the
  disk, and no request pays for it.
- The offload threads that a reload starts anew knew nothing of the reload
  (they kept what Cairo had told them at start), so with a PHP older than
  8.4, or a php.ini whose opcache looks at the disk only now and then,
  `offload()` could run the old code after a reload.
- `move_uploaded_file()` and `is_uploaded_file()` work again on the uploads
  of a classic script: since classic requests run on their thread's own
  stack, both fell back to PHP's own list of uploads, which is empty, so
  `move_uploaded_file()` returned false (WordPress' media uploads failed).
- A thread that `maxRequests()` or `maxMemory()` recycled, while the code on
  disk did not start (a parse error, other routes in `server.php`), had a
  replacement that died again and again, and after five tries the server
  stopped. Now the old thread stays in its place and serves on, and the
  replacement is tried again after 1 s, 2 s, 4 s and so on, a minute at
  most, with `php thread not replaced` in the log.
- A server no longer dies when opcache restarts its cache. opcache does that
  once the cache is full of stale code (files that changed under a running
  server) or after `opcache_reset()`, at the start of the next PHP request,
  which here is the next PHP thread that starts: a recycled one
  (`maxRequests()`, `maxMemory()`) or one that takes a dead one's place. It
  then wiped the cache under the threads that were running code from it, and
  the process ended with `zend_mm_heap corrupted`. Now no thread starts once
  opcache has scheduled a restart: the server finishes its requests and
  starts anew in place, under the same process id, with the reason in the
  log (`restarting in place`). Connections are refused until the new process
  listens.
  This needs PHP 8.4 or newer, where opcache tells of the restart; with an
  older PHP the server still dies.
- `cairo serve` no longer leaves its directory of runtime files
  (`cairo-runtime-*` in the temporary directory) behind when it stops.
- A PHP thread that died of a fatal error left the stacks of the fibers that
  were waiting on it behind: two memory mappings for each, and the memory
  they had touched. A server that lost threads while it held thousands of
  requests ran into the system's limit of mappings, and then no fiber could
  start (`Fiber stack protect failed`). The stacks are freed when the thread
  ends.

## [0.5.0] - 2026-11-23

Mostly speed, and a smaller API. A fiber no longer has a goroutine: sleeps,
channels and socket waits park on their own PHP thread, and Go is asked only
for what Go does. On the benchmark machine, plain PHP serves about 35% more
requests per second, a MySQL route about 70% more, gRPC streams 3 to 4 times
as many messages, and uploads and large answers about twice as many.

**Upgrading from 0.4.** This release removes `Cairo\Sql`, `Cairo\Http\Client`,
the Revolt driver, `App::repeatedQueries()` and the `cors()`, `rateLimit()`
and `gzip()` middleware; Removed below says what to use instead. Two
smaller changes can reach existing code: a fiber whose offload thread dies
gets an `OffloadException` (was `Context\Canceled`), and
`Grpc\ClientStream::send()` returns once the request is queued, so a write
error comes from the next `send()` or `closeSend()`. Update the stubs
package to `^0.5`, and use `cairophp/octane` with this release for
Laravel's fiber mode.

### Added

- `Cairo\RequestLocal::register($class, ...$properties)`: static
  properties that keep one value per request, swapped in C when fibers of
  different requests take turns on a thread. The first step to running
  Laravel without isolated mode (#22).
- `$http->publicDir($dir)`: serve a document root (Laravel's `public/`) from
  Go, with every path that is not a file going to the routes. PHP files and
  hidden files are never served (#24).
- `App::detectLeaks()`: a development aid that logs the static properties a
  request changed but that are not request-local, so one request could read
  another's value. Caches that only gain keys are not reported (#25).

### Changed

- Isolated mode: requests wait in Go in one first-in, first-out queue and go
  to the next free thread, instead of queuing on a thread behind its slow
  requests. Laravel (Octane) p99 at 256 connections: 2.1 s to 0.6 s (#23).
- Internal, no change in behaviour: Cairo is split into a core engine and
  extensions. The core (`internal/core`, with its PHP files in
  `internal/core/php`) has the PHP threads, the fiber scheduler, dispatch,
  waiting and the op registry; the servers, clients, hooks, database drivers
  and diagnostics are extensions in `internal/sapi`, `php/` and the server
  packages, and join the core only through what it exports
  (`core.RegisterOp`, `RegisterPHP`, `RegisterC` and the rest; `AGENTS.md`
  has the list). A test fails when the core names an extension in Go, C or
  PHP (`internal/core/boundary_test.go`). Ten move-only steps, measured at no
  cost (#26 to #35).
- Performance: Cairo's own C code is compiled with `-O2`. The build scripts
  set `CGO_CFLAGS` to PHP's include paths, which dropped the optimization
  that Go asks for by default, so every build had compiled that code
  without any. A Go operation or a wait among 64 fibers is about 8% cheaper,
  and the PostgreSQL benchmark route serves 3.6% more requests per second (#36).
- Performance: opcache holds Cairo's own PHP files. The engine writes them
  when the server starts, and opcache leaves out a file that changed in the
  last two seconds, so every PHP thread compiled the runtime itself, with no
  optimizer and nothing shared between threads. The files now get an old
  modification time (#36).
- Performance: on glibc builds, a call from a PHP fiber into Go no longer
  makes Go's runtime fetch the thread's stack from the system each time (a
  `sched_getaffinity` system call and an allocation). Cairo reads each
  thread's stack once and answers from that (#36).
- Performance: the engine keeps the calls a PHP thread took and the fibers
  that live on it in tables of that thread, which only the thread itself
  uses, in place of two maps shared and locked by all threads (#36).
- Performance: a request's bookkeeping in Go (its call, its root fiber,
  their channels and the buffer of its event) is reused from one request to
  the next instead of allocated for each: eight allocations and about 1 kB
  less per request (#36).
- Performance: a request's fibers wait under the context of the server's
  request itself. The engine made a context of its own under it for every
  request and ended it when PHP answered, which the server's context does
  anyway once the request is done: five allocations less per request (#36).
- Performance: a request goes to a PHP thread that is already running PHP
  and will be back for its next event within 50 µs, when there is one,
  instead of waking a thread that sleeps. A thread that holds 32 more
  requests than the least busy one, or that has run one fiber for long, is
  still passed over (#36).
- Performance: the arguments of a Go operation (the gRPC
  and network clients, the cache purge) cross from PHP to Go in the binary
  format that results already come back in, instead of as JSON text: no
  `json_encode()` in PHP, and Go reads them about three times as fast. An
  operation that runs on the PHP thread gets its result back the same way. A
  string argument may now hold any bytes, where JSON refused text that was
  not UTF-8 (#36).
- Performance: a fiber in `Cairo\sleep()`, in a hooked `sleep()` or
  `usleep()`, or blocked on a `Cairo\Channel`, in `select()` or on a
  `Cairo\Pool` now waits on its PHP thread, which keeps the timers itself,
  instead of on a goroutine: nothing crosses to Go, and a sleep or a channel
  hand-over between two fibers costs about a microsecond where it cost 35 to
  70. A thread whose fibers keep each other busy still takes new requests
  and Go's answers every 64 fibers. A thread that gave Go an operation and
  has nothing else to run watches for a few microseconds whether the answer
  is there before it sleeps, which that of a short operation is: about a
  third off the time of a Go operation when nothing else runs on the thread (#36).
- Requests and answers cross between Go and the PHP threads in queues that
  neither side calls the other for. A thread used to call into Go for its
  next event and to hand over an answer, and each call held one of Go's
  processors, which Go's scheduler then took back and gave out again: a
  route that computes for 350 µs cost 5.7 thread switches per request. A
  thread now sleeps and wakes in C, and one goroutine collects the answers
  of all threads. Measured at 64 connections: 8% more requests per second
  on a route that answers at once and on one MySQL query, 10% more on the
  route that computes. `offload()` and a Go operation of a thread with
  nothing else to do take longer for now (about 28 µs and 6 µs), and one
  PostgreSQL query per request does 3% fewer requests (#36).
- Performance: a fiber no longer has a goroutine and a context in Go.
  `async()` and the derived contexts (`withTimeout()`, `withDeadline()`,
  `withCancel()`) are PHP alone, a Go operation runs under its request's
  context, narrowed to the deadline of the context that asked, on a
  goroutine that then waits for the thread's next operation, and `cancel()`
  ends the operations in flight under the context. `async()` + `await()`
  takes 1.4 µs instead of 3.6, `withTimeout()` + `cancel()` 0.36 µs instead
  of 2.9, and the hello benchmark serves 2.0% more requests per second.
  Derived contexts now also work outside a request thread, and the internal
  `Context::$fiberId` is gone (#36).
- Performance: a fiber that waits on a socket (PDO MySQL and everything else
  on PHP's streams, curl) no longer asks Go. Each PHP
  thread has an epoll of its own: the fiber arms its socket there and parks
  on the thread, the thread's loop asks once a turn which sockets are ready,
  and a thread with nothing to run sleeps in its epoll, where Go wakes it
  through an eventfd. The stream's timeout and the context's deadline are
  timers of the thread. One MySQL query for each request: 20% more requests
  per second with 22% less CPU for each, and 0.7 thread switches a request
  instead of 1.7; a curl transfer costs 18% less CPU. The wait of a
  millisecond on the thread itself, which stood in for this, is kept only
  where a thread serves one request at a time (isolated mode): next to other
  requests it cost 4 to 7% (#36).
- Performance: an `offload()` job goes from its request thread straight into
  the inbox of an offload thread, and its result straight back, with no
  goroutine on the way and no base64 or JSON around the serialized bytes:
  two wake-ups of threads where it took four. An empty job takes 36 µs where
  it took 100 µs, and a job of 50 µs costs 87 µs of CPU where it cost 165
  µs. The wait still ends with the fiber's context while the job runs on. A
  fiber whose offload thread stops in the middle of its job now gets an
  `OffloadException` (it was `Context\Canceled`), and a result that cannot
  be serialized is an `OffloadException` for its caller instead of the end
  of the offload thread (#36).
- `Cairo\Channel`: `send()` into a channel with room and `recv()` of a
  buffered value no longer go through `select()`, and neither do `trySend()`
  and `tryRecv()`: a send and a receive with nobody waiting take 0.1 µs
  instead of 1.2 µs, and a `select()` that finds a channel ready less than
  half its time. Nothing changes in what they do (#36).
- The scheduler of a PHP thread keeps its fibers in C: the context each
  fiber runs under, the fibers that wait for their next task, the queue of
  those to resume, and the parked waits with their timers. A `sleep(0)`
  takes 0.7 µs instead of 1.4 µs, `Context::current()` 33 ns instead of 69
  ns, and a route that queries MySQL through PDO, which parks its fiber for
  every wait on the socket, answers 16% more requests per second. Fibers
  that sleep until the same moment wake in the order they went to sleep (#36).
- Performance: a gRPC message goes between protobuf's bytes and PHP's array
  directly, with no message object and no JSON text in between, in the
  server and in `Cairo\Grpc\Client`. Handlers and generated classes see the
  same arrays as before; a message with a `google.protobuf` type, a type
  that is not proto3 and any unusual value still go through protojson.
  Unary calls served: 11% more per second (ghz at 64 concurrent calls, 4
  PHP threads on 2 CPUs); a route that makes one through the client: 3 to
  8% more (#39).
- Performance: a gRPC stream no longer costs a Go operation per message, on
  either side. `send()` of a handler's stream and of a client's stream
  queues the message in Go with one call, and Go reads what the other side
  sends ahead of PHP (64 messages or 1 MiB at most), so that one `recv()`
  brings all that has arrived. With 100 messages per call: a handler that
  sends them answers 1,539 to 4,337 calls per second and one that reads
  them 977 to 4,082 (ghz, as above); a route that reads them through the
  client 802 to 3,140 requests per second and one that sends them 811 to
  3,244 (wrk at 32 connections) (#39).
- gRPC, at the edges: a reply that holds `NAN`, `INF` or a string that is
  not UTF-8 ends its call with INTERNAL (the handler's fiber ended with an
  uncaught exception before). `ClientStream::send()` returns when the
  request is queued, as `ServerStream::send()` does: a request that could
  not be written is thrown by the next `send()` or by `closeSend()`, which
  returns once all are written. A message that cannot be read ends the
  reading of its stream, where the next `recv()` went on to the message
  after it (#39).
- Performance: PDO PostgreSQL sends each request to Go, and gets its
  answer, as an array in Cairo's binary form instead of JSON text, and the
  parameters of a statement, COPY data and the bytes of a large object are
  no longer base64 on the way. A route with one query: 2.6% more requests
  per second (wrk at 64 connections, 4 PHP threads on 2 CPUs) (#39).
- Performance, HTTP: a request's way between net/http and PHP allocates
  less (21 allocations where there were 45, for a request with a browser's
  headers): PHP's answer is decoded from one copy with one slice for all
  header values, which the response then shares. A request with 13 headers,
  two MySQL queries and a 1.5 KB JSON answer: 4% more requests per second (#40).
- Performance, HTTP: a route with `->cache()` looks in the cache before it
  reads the request, so a request that the cache answers builds nothing for
  PHP: 6% more requests per second on a cached page. A GET that carries a
  body gets the cached answer without the body being read, also a body past
  the 32 MiB limit, which was answered with 413 before (#40).
- Performance, HTTP: large bodies are copied less. An upload is read into
  one buffer sized from its `Content-Length` (of which 1 MiB is taken on
  trust; past that the buffer grows with what arrives) and copied once on
  its way to PHP: 1 MB uploads about twice as many per second, 100 KB
  uploads too. An answer of 32 KiB or more is written to the client from
  the memory PHP's thread handed over, without a copy in Go: 58% more 1 MB
  answers per second, 50% more of 100 KB. A request whose `Content-Length`
  is past the 32 MiB limit is refused with 413 before its body is read (#40).
- Performance: `Request::header()` finds a name in its usual spelling
  (`Content-Type`) with one lookup instead of a loop over all headers, and
  `Request::query()` parses the query string once per request (#40).
- Performance: a read or a write on a hooked socket (PDO MySQL, streams) is
  tried at once, and the fiber waits only when the socket is not ready.
  Before, each one first asked the kernel whether the socket was ready. A
  request with two MySQL queries makes 4 system calls fewer, of 20; its
  requests per second do not change measurably (#41).
- A thread that is recycled (`maxRequests()`, `maxMemory()`) serves until
  its replacement has run `server.php`. Before, the new thread took its
  place while it still booted, and requests waited behind the boot: with
  Laravel through Octane, the slowest 0.1% of requests under a light load
  took 15 ms and now take 8 ms. For the length of the boot the old thread
  serves past its limit and both hold their memory (#41).
- Performance: a fiber that waits on a hooked socket (a PDO MySQL query, a
  stream, curl) is armed in its thread's epoll and parked by one call into
  C, and the thread's loop wakes it without running PHP. Before, each wait
  ran seventeen PHP functions and made an object, and the loop called PHP for
  every socket that was ready. A wait takes 2 µs less of the thread's time
  (5.2 to 3.2 µs, measured inside the server). The requests per second of a
  request with two MySQL queries rise by about 2%, which is inside what the
  benchmark machine can tell apart (#42).

### Removed

- `App::repeatedQueries()`, the repeated query detector. Find N+1 queries
  with the tools of your framework (Laravel's `preventLazyLoading()`, the
  Symfony profiler) or the database's own statement log (#38).
- `Cairo\Sql` (`Db`, `Tx`, `SqlException`, `Bytes`). PDO is the way to a
  database: `new PDO('pgsql:...')` is Cairo's Go-backed driver and takes
  `cairo_pool=N` for a pool shared by all threads, and PDO MySQL waits
  without blocking through the socket hook. The binary no longer carries
  the Go MySQL driver (#38).
- `Cairo\Http\Client`. Use curl, or a client built on it such as Guzzle:
  `curl_exec()` suspends only its fiber, and the slow request log still
  counts the call under `http` (#38).
- `Cairo\Revolt\Driver`, the driver for Revolt, Amp and ReactPHP's fiber
  adapters. Apps written for those event loops no longer run on Cairo's
  scheduler (#38).
- `Middleware::cors()`, `Middleware::rateLimit()` and `Middleware::gzip()`.
  Set these in the reverse proxy in front of Cairo or in the framework.
  `requestId()`, `accessLog()`, `maxBody()` and `timeout()` stay (#38).

### Fixed

- Stopping the server, or a thread that is recycled, no longer cuts a request
  off in the middle: a thread finishes what it holds before it ends, also
  the requests whose client has left and the fibers that still wait for Go.
  Before, PHP destroyed those fibers where they waited, and fiber mode
  could log `FiberError: Cannot suspend in a force-closed fiber` for each
  (seen under Laravel when a stop met a MySQL connect in flight). The same
  line after a handler's `exit()` is gone too (#37).
- PDO PostgreSQL with `cairo_pool=N`: a statement on a PDO object that was
  just taken from a `Cairo\Pool` could fail with "the connection is busy
  with another query" while the request that had the object before gave its
  server connection back (7 in 490,000 requests in a benchmark) (#37).
- gRPC: a damaged request no longer stops the server. protobuf-go panics on
  a map entry whose key comes a second time with another wire type, and in
  a client-streaming or bidirectional method nothing recovered that panic.
  Such a message now ends its call with INTERNAL, like any other that
  cannot be read (#39).
- `Cairo\Grpc\Client`: the same damaged message in a reply, from a server
  that an app calls, no longer stops the Cairo process that made the call.
  The call ends with INTERNAL (#39).
- `App::detectBlocking()` no longer blames one fiber for the time of
  several. Fibers that became ready at the same moment (their sleeps ended
  together, or one request began several tasks) run one after the other,
  and the detector counted them as one: ten that each computed for 30 ms
  were reported as a request that kept its thread for 120 ms. It now counts
  each fiber from where it began. Code that really blocks is reported as
  before (#43).

## [0.4.0] - 2026-11-19

### Added

- `App::slowRequests($seconds)`: log every request slower than that, with
  where its time went (SQL, HTTP, sockets, sleeps, waits, PHP), measured in
  Go with no code in the app (#16).
- `App::repeatedQueries()`: logs a warning when one request runs the same
  statement (by shape, without its literals) N times or more, through PDO
  with any driver or `Cairo\Sql`. Off by default (#17).
- `App::heavyRoutes($seconds)`: warn, once a minute per route, about a
  route that runs PHP for longer than that without yielding, so it can move
  the work to `offload()`. Measured in Go with no code in the app (#19).
- `Cairo\Sql\Db::open()` option `acquire_timeout`: a `Cairo\PoolTimeout`
  when no connection becomes free in time (#12).

### Changed

- A new request no longer goes to a PHP thread that has been running one
  fiber for 5 ms or more without pausing (a CPU loop, an unhooked blocking
  call), while another thread is free of that (#14).

### Fixed

- `Cairo\Sql`: a transaction opened with plain SQL on a pool no longer
  reaches the next request on that connection. `BEGIN`, `START TRANSACTION`,
  `SET autocommit`, `LOCK` and `XA` on `Db` throw a `SqlException` (use
  `transaction()`), a PostgreSQL connection that still comes back in a
  transaction is closed, and `mysql://` URLs refuse `multiStatements` (#12).

## [0.3.0] - 2026-11-19

Connection pools done well: bounded waits, a reset before reuse, connection
lifetimes, and one PostgreSQL pool for all threads.

### Added

- `Cairo\Pool` options: `acquireTimeout` (a `Cairo\PoolTimeout` when no
  connection becomes free in time, and a waiting request leaves the queue
  the moment it is cancelled), `maxLifetime` and `maxIdleTime` (retire old
  connections), and `reset` (run on every connection before it is reused).
- `cairo_pool=N` in a `pgsql:` DSN: PDO objects on every PHP thread share N
  server connections. Each borrows one for the request that uses it; a
  transaction left open is rolled back before the connection is reused.

### Changed

- `Cairo\Pool` rolls back a PDO transaction a request left open before the
  next request gets the connection, and drops a connection whose reset fails.
- A request past its deadline no longer receives a pooled connection it was
  waiting for.

### Performance

- `PDO::inTransaction()` on PostgreSQL no longer calls into Go: every reply
  carries the transaction status.

## [0.2.0] - 2026-11-18

A response cache in Go, and the stubs as their own Composer package.

### Added

- `->cache(ttl, staleWhileRevalidate, vary)` on an HTTP route: Go answers
  repeated GET requests from memory, merges identical requests that arrive
  together into one PHP call, and serves a stale response while one request
  rebuilds it. Responses with `Set-Cookie` or private `Cache-Control`, and
  requests with `Authorization` or `Cookie`, are not cached by default.
- `->cache(tags: [...])` and `Cairo\Cache::purge('tag', ...)`: drop the cached
  responses of tagged routes when the data behind them changes.
- A HEAD request to a cached route is answered from what a GET stored.

### Changed

- The stubs' Composer package is now `cairophp/stubs`, a mirror of `stubs/`
  published with each release; it replaces `cairophp/cairo`.

## [0.1.1] - 2026-11-18

Faster requests, socket waits and curl, and the static binary on PHP 8.5.

### Build

- The static binary is built on PHP 8.5.12 with opcache built in, and CI
  and the release workflow require opcache. The native build (`make php`,
  the Dockerfile) stays on PHP 8.3, so CI covers both.

### Changed

- `register_argc_argv` defaults to 0: PHP 8.5 deprecates deriving `argv`
  from the query string.

### Performance

- A hooked socket wait first polls the socket on the PHP thread for up to
  1 ms when the thread has nothing else to run, instead of going through Go: a
  database on the same network usually answers within that. PDO MySQL point
  queries at one connection went from 2.6k to 3.2k per second; busy threads
  are unchanged.
- A new curl handle takes over the kept-alive connections of a handle that was
  closed on the same thread (up to 4 per thread), so code that makes a handle
  per call, such as Laravel's `Http` client, stops opening a connection each
  time. A Laravel endpoint with two upstream calls went from 388 to 434
  requests per second.
- Request fibers are reused: a new fiber costs a stack mmap and, when freed, a
  TLB shootdown on every CPU. Hello-world requests went from 23k to about 40k
  per second on two cores.
- Go gets one scheduler slot (`GOMAXPROCS`) per PHP thread on top of one per
  CPU, so PHP threads calling into Go no longer queue behind net/http.
  `GOMAXPROCS` in the environment still wins.
- Go's garbage collector runs at `GOGC=400` unless `GOGC` is set: its live
  heap is small, so the default collected every few hundred requests (about
  10% more requests per second for about 12 MiB more memory).
- Events from Go to PHP (requests, I/O results) use a small binary format
  that C decodes straight into PHP arrays, instead of JSON text and
  `json_decode()`; request and response bodies cross as raw bytes instead of
  base64. Hello-world requests about 10% faster, a 64 KiB echo about 4x.
- Hooked `curl_exec()` keeps its connections alive between calls on one
  handle (each call used to open a new one): about 2x the requests per second.
- gRPC `ServerStream::send()` queues the reply without a fiber switch.
- Hooked socket waits (PDO MySQL, streams, curl) reach Go without JSON, and
  the poller keeps a socket in epoll between waits: about 9% more MySQL
  queries per second.
- `Cairo\Sql` on MySQL interpolates parameters by default
  (`interpolateParams=true`): one round trip per query instead of three,
  about 35% more queries per second.

### Fixed

- Hooked curl took 200 ms or more per transfer once the process had 1024 or
  more descriptors open (any busy server): it found curl's sockets with
  `curl_multi_fdset()`, which cannot hold higher numbers, and fell back to
  polling every 100 ms. `curl_exec()` now learns its sockets
  from curl's socket callback, and `curl_multi_select()` uses
  `curl_multi_waitfds()` where libcurl has it (8.8 and later, as in the static
  binary).
- Curl handles of failed `async()` tasks and cancelled requests are freed when
  the request ends: their exceptions kept them in reference cycles until PHP's
  collector ran, and each one held two descriptors. Cairo now collects cycles
  after a failure, at most once a second per thread.
- `Cairo\Pool` drops a connection whose request was cancelled while holding
  it, and `with()` drops it when the callback throws, instead of handing a
  broken connection to the next request.
- `Cairo\Sql` keeps `max_open` idle connections by default (was 2, which
  reconnected for most queries under load).
- A request cancelled by its client no longer logs a stack trace.

## [0.1.0] - 2026-11-17

The first release: one static binary that serves HTTP and gRPC declared in
PHP, with many requests per PHP thread as fibers.

### Serving

- `cairo serve server.php`: servers, routes and gRPC services declared in PHP,
  served by Go's net/http and grpc-go, on one pool of PHP threads (#1).
- Every request in its own fiber with its own goroutine; `async()`, `await()`,
  `all()`, `Cairo\sleep()` (#1), `Cairo\Channel` and `select()` (#25).
- `Cairo\Context`: deadlines, cancellation and per-fiber values that child
  fibers inherit (#2), with `withTimeout()`, `withDeadline()`, `withCancel()`,
  `cancel()`, `run()`, `value()` (#26) and `done()` (#25).
- Hard deadline stop, even in CPU loops: `DeadlineExceeded`, then a forced
  unwind (#19).
- Go middleware declared from PHP: request ids, access log, CORS, rate limits,
  body limits, timeouts and gzip (#5); panic recovery (#30).
- Isolated mode for code that is not fiber-safe, with superglobals, `echo`,
  `header()` and `Cairo\Resettable` resets (#6); file uploads (#7).
- PSR-7 and PSR-15 handlers, Symfony and Laravel kernels, `$http->fallback()`
  (#27, #38).
- `offload()` to a separate pool of CPU threads (#1), with task objects (#32).
- Thread supervision: crashed PHP threads are replaced, and threads are
  recycled by request count or memory (#23).
- `App::maxInFlight()` backpressure (#31) and `App::detectBlocking()` (#33).
- Cairo's own SAPI, `PHP_SAPI === 'cairo'` (#20).

### gRPC

- `cairo gen`: typed PHP messages, enums, service interfaces and clients from
  `.proto` files, with no protoc (#4, #16).
- Unary and all streaming kinds, server and client (#17); health and reflection
  built in (#1); `Cairo\Grpc\Client` (#16).

### Runtime hooks

- Blocking PHP functions suspend only their fiber: `sleep()` and friends,
  sockets and streams (#2), `connect`, DNS and curl (#3), `curl_multi_select()`
  (#8).
- TLS through Go for `ssl://`, `tls://` and `https://` (#9), client
  certificates (#11), STARTTLS (#14) and turning TLS off (#22).
- `Cairo\Pool` for per-fiber connections (#3).

### Go-backed APIs

- `pdo_pgsql` backed by pgx, no libpq (#10), with bytea streams (#11),
  LISTEN/NOTIFY and COPY (#12) and large objects (#21).
- `Cairo\Http\Client` on Go's net/http (#13).
- `Cairo\Net`: connections, listeners, datagrams and DNS (#15).
- `Cairo\Sql`: PostgreSQL (#36) and MySQL/MariaDB (#40) through database/sql,
  with a process-wide pool and fiber-bound transactions.
- `Cairo\Revolt\Driver`: Amp v3 and other Revolt libraries on Cairo's
  scheduler (#35).

### Build and tooling

- PHP built with opcache and the common extensions (#18).
- One static musl binary, `make static`, with cached library and PHP layers
  (#24, #37), for amd64 and arm64.
- IDE stubs and a Composer package with a PHPStan include (#34); typed gRPC
  streams and generated messages for static analysis (#39).
- License notices for adapted code (#29); Cairo is licensed under Apache-2.0.

### Fixed

- `Cairo\Sql` returns timestamps in UTC instead of the server's time zone
  (#40).

[Unreleased]: https://github.com/cairophp/cairo/compare/v0.21.2...HEAD
[0.21.2]: https://github.com/cairophp/cairo/compare/v0.21.1...v0.21.2
[0.21.1]: https://github.com/cairophp/cairo/compare/v0.21.0...v0.21.1
[0.21.0]: https://github.com/cairophp/cairo/compare/v0.20.0...v0.21.0
[0.20.0]: https://github.com/cairophp/cairo/compare/v0.19.0...v0.20.0
[0.19.0]: https://github.com/cairophp/cairo/compare/v0.18.0...v0.19.0
[0.18.0]: https://github.com/cairophp/cairo/compare/v0.17.0...v0.18.0
[0.17.0]: https://github.com/cairophp/cairo/compare/v0.16.1...v0.17.0
[0.16.1]: https://github.com/cairophp/cairo/compare/v0.16.0...v0.16.1
[0.16.0]: https://github.com/cairophp/cairo/compare/v0.15.4...v0.16.0
[0.15.4]: https://github.com/cairophp/cairo/compare/v0.15.3...v0.15.4
[0.15.3]: https://github.com/cairophp/cairo/compare/v0.15.2...v0.15.3
[0.15.2]: https://github.com/cairophp/cairo/compare/v0.15.1...v0.15.2
[0.15.1]: https://github.com/cairophp/cairo/compare/v0.15.0...v0.15.1
[0.15.0]: https://github.com/cairophp/cairo/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/cairophp/cairo/compare/v0.13.4...v0.14.0
[0.13.4]: https://github.com/cairophp/cairo/compare/v0.13.3...v0.13.4
[0.13.3]: https://github.com/cairophp/cairo/compare/v0.13.2...v0.13.3
[0.13.2]: https://github.com/cairophp/cairo/compare/v0.13.1...v0.13.2
[0.13.1]: https://github.com/cairophp/cairo/compare/v0.13.0...v0.13.1
[0.13.0]: https://github.com/cairophp/cairo/compare/v0.12.1...v0.13.0
[0.12.1]: https://github.com/cairophp/cairo/compare/v0.12.0...v0.12.1
[0.12.0]: https://github.com/cairophp/cairo/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/cairophp/cairo/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/cairophp/cairo/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/cairophp/cairo/compare/v0.8.1...v0.9.0
[0.8.1]: https://github.com/cairophp/cairo/compare/v0.8.0...v0.8.1
[0.8.0]: https://github.com/cairophp/cairo/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/cairophp/cairo/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/cairophp/cairo/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/cairophp/cairo/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/cairophp/cairo/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/cairophp/cairo/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/cairophp/cairo/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/cairophp/cairo/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/cairophp/cairo/releases/tag/v0.1.0

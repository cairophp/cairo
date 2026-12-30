# Thread supervision

A fatal error (a function that is declared twice, say) ends the whole PHP
thread, not only the request that caused it. Cairo answers the requests that
thread was running with 500 (gRPC `INTERNAL`), logs the PHP error, and starts
a fresh thread in its place; requests still waiting for that thread are served
by the new one. A thread that keeps dying right after it starts stops the
server instead of restarting forever.

## Memory

In fiber mode, from Cairo 0.21 on, each request has `memory_limit` for
itself, as under PHP-FPM, however many run on its thread. One that passes it
ends alone: its client gets a 500 (gRPC `INTERNAL`), the log has the error
with its file and line, and the requests beside it notice nothing.

```
cairo: Error: Allowed memory size of 134217728 bytes exhausted (tried to allocate 2097152 bytes) in /app/src/Report.php:41
```

- **What the request had is given back.** Its destructors run, so a
  connection of a [pool](pools.md) goes back and a lock is released. Its
  `catch` and `finally` blocks do not run: code that goes on is what used
  the memory up.
- **`ini_set('memory_limit', '512M')` in a request is that request's own**,
  and is over with it.
- **A task counts for its request.** `async()` and `go()` do not get a limit
  of their own.
- **The limit is not exact.** PHP looks at it when it needs memory of the
  system, 2 MiB or more at a time, so a request can have some more before it
  is stopped.
- **`memory_get_usage()` is the thread's**, with every request on it.
- **What code keeps in static properties is the thread's too.** Once that
  alone has come to `memory_limit`, the thread is replaced between two
  requests, and none of them fails.

Many requests together can so have more than the machine: see
[When memory is almost full](overload.md#when-memory-is-almost-full).

This needs PHP 8.6, or a release of PHP 8.3 to 8.5 that has the hard limit
below (all that Cairo ships have it). With an older PHP, with a Cairo before
0.21, and in [isolated and classic mode](modes.md), where a thread has one
request at a time, passing `memory_limit` is a fatal error of the thread.

A request that does not fit in `memory_limit` when it arrives (a large body,
say) gets a 500 before its handler runs, in every mode.

### The hard limit

PHP 8.6, and the newest releases of PHP 8.3 to 8.5, have a second limit, the
hard one (`memory_hard_limit_percent`, twice `memory_limit` by default):
past `memory_limit` the request is ended at PHP's next safe
point, and an allocation that would pass the hard limit before that ends
PHP's process at once, which under PHP-FPM is the process of one request.
Under Cairo it is a fatal error: it ends the thread that made the
allocation, with every request on it, and the server serves on. One call
that asks for more than `memory_limit` at once can do that (a file of 300 MB
read into a string). So can, now and then, a small loop that PHP's JIT
compiled, when it calls your own functions and none of PHP's: PHP looks at
neither limit nor deadline in there, and the loop goes on to the hard limit.
PHP prints its own line to the server's output first, with the sizes:

```
Hard memory limit of 268435456 bytes exhausted (tried to allocate 1073741824 bytes) in /app/src/Report.php on line 41
level=ERROR msg="PHP Fatal error:  Hard memory limit exhausted (PHP's own line before this one has the sizes): the PHP request ends, not the server in /app/src/Report.php on line 41"
```

A script ends there with status 137, as under PHP's own command line. So
does a server with `--threads 1`, where the requests run on the program's
own thread.

In Cairo 0.19.0 and 0.20.0 a request that passed the hard limit left a lock
of PHP's taken, and the requests after it that made a temporary file waited
for ever. Later releases do not. Until you can update, set this in
`php.ini`:

```ini
memory_hard_limit_percent = 100000
```

To keep slow leaks in check, a request thread can be replaced on purpose:

```php
Config::maxRequests(10_000);   // after this many requests
Config::maxMemory('256M');    // or once memory_get_usage() reaches this, checked after each request
```

Cairo starts the replacement first. The old thread keeps serving until the new
one has run `server.php`, which is where a framework boots, so no request
waits for that boot. Then new requests go to the new thread, and the old one
finishes the requests it holds before it exits. No request fails. For the
length of the boot the old thread serves past `maxRequests()`, and both
threads hold their memory.

An old thread lives for as long as its longest request: a WebSocket, or a
stream that its client reads slowly, keeps it, with the memory the app had
on it. So only as many replaced threads as the server has request threads
(`--threads`) may still hold requests at a time. A thread that reaches its
limit while that many are still finishing is not replaced yet: it serves
on, the log says `php thread not recycled yet`, and it is replaced when one
of them has ended. No request is cut short for it. If you see that line
often, your longest requests outlive your limits: raise `maxRequests()`, or
give long requests a deadline ([`Middleware::timeout()`](middleware.md)).
A [reload](reload.md) is not counted: it replaces every thread at once, on
purpose.

The replacement reads the code that is on disk now. When that does not start
(a parse error, an exception in `server.php`, or other servers and routes
than the running server has), the old thread stays and serves on, and Cairo
tries again after 1 s, 2 s, 4 s and so on, a minute at most. The log says
`php thread not replaced` each time, with PHP's error above it.

`Config::maxInFlight(requests: 100)` caps the requests each request thread
holds at once. Requests over the cap wait in Go until one finishes, or until
their own deadline. A waiting request costs a goroutine, not PHP memory.
`examples/supervise` shows both. Which waiting request goes next when there
are more of them than the server can run, and for how long one waits, is on
the [overload](overload.md) page.

## When opcache has to restart

opcache keeps the compiled code of every PHP thread in one shared memory. It
empties that memory and starts over when it is full and part of it is stale
(the code of files that have changed on disk since), or when the app calls
`opcache_reset()`. PHP can only do that safely when nothing runs code from the
cache, which in a server of threads means: in a new process.

So when opcache asks for its restart, Cairo starts no PHP thread any more.
The threads that run serve on. The next time a thread would start (one is
recycled, or one has died), the server stops as it does on SIGTERM, with the
requests in flight finished, and starts anew in place, under the same process
id:

```
level=WARN msg="restarting in place" because="no PHP thread can start until the process has started anew: opcache's memory is full (opcache.memory_consumption)"
```

Until the new process listens, connections are refused: for as long as your
app takes to start, after the requests in flight. To make it rare:

- Give opcache room for your code: `opcache.memory_consumption` (128 MB by
  default) and `opcache.max_accelerated_files`. The log names the one that
  ran out.
- Do not call `opcache_reset()` in a deploy, as is done for PHP-FPM. Restart
  the server instead: a new process has an empty cache.
- Give the server its new code on purpose when you deploy, with a
  [reload](reload.md) or a restart. Threads that are recycled later read
  the files as they are on disk then, and each changed file leaves its old
  code behind in the cache. A reload does too, so a server that is reloaded
  many times between restarts needs more room.

This needs PHP 8.4 or newer, where opcache tells Cairo of the restart. The
default binary and image have PHP 8.6. Cairo with PHP 8.1 to 8.3 (the `php8.3`
binary and image, or a build of your own) cannot see the restart coming: there it ends the process with
`zend_mm_heap corrupted`, so the three points above are what keeps it away.

## Stopping the server

On SIGINT or SIGTERM Cairo stops accepting connections and waits for the
requests in flight, for `--grace` at most (30 s by default). With
`--drain 5s` it first keeps serving for that long while its
[readiness probe](observability.md) answers 503, so a load balancer stops
sending before connections close.

An app with several servers (HTTP and gRPC, say) stops them all together,
and each has the whole of `--grace` (up to 0.20.0 they stopped one after
another). So a request in flight cannot call another server of its own app
over the network once the stop has begun: that server takes no new
connection any more. Call the code directly there, or finish such calls
within `--drain`, while every server still serves.

Then each PHP thread finishes what it still holds before it ends: a request
whose client has left runs to its end, `finally` blocks included, and so does
a task that [goes on after its
request](context.md#a-task-that-goes-on-after-its-request). What PHP wrote to
a `tls://` stream before it closed it is sent before the process ends (from
0.21). Once the grace time is over, the server exits with whatever is left.

A fatal error ends its whole thread: the requests that thread was running get
500, and Cairo starts a fresh thread. `exit()` in a handler ends its request
alone, and what was echoed until then is the answer (from 0.21; before, it
ended the thread too). `exit()` in a task ends the task, and in a callback of
[`Context::defer()`](context.md) it still ends the thread.

A running server keeps its own PHP files in a folder of the temporary
directory (`cairo-runtime-*`, about half a megabyte) and removes it when it
stops. A server that is killed (SIGKILL, the kernel out of memory) or
crashes removes nothing. Each server holds a lock on its folder for as long
as its process lives, and a server that starts removes the folders of its
own user whose lock is free, so only what a dead server left goes and a
running server's folder is never touched. A folder from a release before
this one has no mark of that lock and stays: remove those by hand once no
older server runs.

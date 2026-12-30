# Time slices

In fiber mode the requests of a PHP thread take turns. A request runs until
it waits (a query, an HTTP call, a `sleep()`), and then the next one runs.
A request that computes instead of waiting would keep the others waiting
for as long as it computes.

Time slices bound that. A request whose PHP code has computed for 5 ms
gives way to the thread's other requests, and goes on when they have had
their turn. Nothing is thrown and the code is not told: it goes on where it
was, as after a wait. The 5 ms are CPU time: what a request spends waiting,
or its thread spends waiting for a CPU, is not counted.

They are on, with nothing to set. To change the length, or to turn them
off:

```php
Config::timeSlice(0.01);   // seconds: 10 ms. 0 turns them off
```

```sh
cairo run --time-slice 10ms server.php    # or CAIRO_TIME_SLICE=10ms
cairo run --time-slice 0 server.php       # a request has its thread until it waits
```

## What they change

One request that computes for 200 ms kept every request that had begun on
its thread waiting for it. Measured on a cloud machine, the server on 2 CPUs
with 2 PHP threads: 32 connections ask for a page that waits 2 ms, beside
one connection that asks for a page of 200 ms of PHP again and again, for
8 seconds. Three rounds each; the table has their range for the page that
waits.

| | Answers in 8 s | 90th percentile | 99th percentile |
|---|---|---|---|
| Slices off | 46,600 to 48,400 | 184 to 197 ms | 375 to 384 ms |
| Slices of 5 ms | 81,400 to 84,600 | 3.9 to 4.2 ms | 7.9 to 9.9 ms |
| Go's `net/http`, for comparison | 84,500 to 86,300 | 3.7 to 3.8 ms | 5.9 to 6.3 ms |

The heavy page was answered 44 or 45 times in each of them: it is not
slowed. New
requests also go to the thread that has no such request, as they did before
for a thread that one request kept.

## After a whole slice

A request that has computed for a whole slice has shown that it computes.
From then on, until it next waits, its slices are a quarter as long: 1.25 ms
with the default of 5 ms, and never less than 1 ms. The requests beside it
then wait a quarter as long for each of their turns, and a request that
computes for less than a slice is not affected at all.

It matters once more requests compute than there are PHP threads. The same
test with three connections on the page of 200 ms of PHP, on the same 2
threads (two rounds each; the heavy page here does a fixed amount of work,
so its time can be compared):

| | Answers in 8 s | 90th percentile | 99th percentile | One heavy request |
|---|---|---|---|---|
| Every slice 5 ms | 12,300 to 13,900 | 91 to 104 ms | 155 to 185 ms | 305 to 343 ms |
| Shorter after a whole one | 47,500 to 49,300 | 7.9 to 8.1 ms | 12.8 to 13.3 ms | 333 to 436 ms |
| Go's `net/http`, for comparison | 9,500 to 9,900 | 40 to 41 ms | 60 to 63 ms | 346 to 366 ms |

A heavy request waits behind the thread's other requests for one whole
slice at the most, whatever its own slice is, so beside requests that keep
the thread busy it has a fifth of the thread at the least.

## What they cost

A request that computes for less than a slice between two waits is never
switched, and a server whose requests are all like that pays nothing: no
part of the server wakes up for slices there. Each PHP thread has a timer on
its own CPU time, which it sets as it goes on to a request (two cheap system
calls a slice at most), and the one small thread that asks a request to
give way sleeps until such a timer ends. It does not look at the threads
from time to time.

Counted on a laptop (4 cores, 8 threads; the server on 2 CPUs with 4 PHP
threads, 64 connections, 10 seconds at full load), how often that thread
woke:

| Page | CPU for a request | Wake-ups in 10 s |
|---|---|---|
| Laravel, hello | 0.46 ms | 0 |
| Symfony, a list of posts | 0.48 ms | 0 |
| Laravel, one row from MySQL | 1.6 ms | 0 |
| Laravel, a list of 50 rows | 3.2 ms | about 12 |

And the CPU a request costs with slices on against off, on the same laptop,
two servers side by side with 4 PHP threads each on 2 cores they share,
three rounds in each order of the two:

| Page | CPU for a request | Requests a second |
|---|---|---|
| Symfony, a list of posts | +0.1% | -0.7% |
| Laravel, a list of 50 rows | +0.3% | -0.1% |
| Laravel, one row from MySQL | +0.7% | -0.7% |
| Laravel, hello | +1.3% | -1.3% |

The rounds of the hello ranged from +0.7% to +5.1% in one order and from
-1.0% to +0.9% in the other, and its server woke nothing for slices, so
that row is within what the test can tell. With one PHP thread for each CPU
every page was within 1% either way.

A timer on CPU time ends at a tick of the kernel's clock. Where a tick is
1 ms the slices are as long as they are set. On a kernel with a tick of
4 ms (many servers' kernels) the first slice of a request can be up to 4 ms
longer than the setting, and its later slices are exact.

## What a slice does not do

- **It does not make CPU work free.** A request that computes for a second
  still takes a second of its thread's CPU. The other requests get their
  turns in between, and each takes longer than it would on an idle thread.
  Long work belongs in [`offload()`](concurrency.md), which has threads of
  its own, and [`heavyRoutes()`](heavy-routes.md) still names the routes
  that compute: a slice's end does not hide them.
- **It does not end inside one call of a C function.** A fiber gives way
  between two statements of PHP. `password_hash()` with a high cost, an
  image resize or a `json_encode()` of a large array is one call, and it
  holds the thread until it returns. So does a wait in a C extension that
  [blocks](nonblocking.md). [`detectBlocking()`](blocking.md) reports
  those. A request that comes out of a call that computed has had its
  slice and gives way then; one that comes out of a call that waited has
  not, because a wait is no CPU time.
- **It ends only where PHP can be interrupted.** PHP looks for the end of
  a slice at a jump (a loop, an `if`), as a function begins and after a
  call of one of its own functions. Code that the JIT has compiled has
  fewer such places, and a tight loop that only calls small methods can end
  up with one alone, where a function of PHP's own returns (`strlen()`, the
  clock, a string or an array function). A slice ends there too, from PHP
  8.4 and from 0.20: beside such a loop, a page that
  waits 2 ms was answered within 9 ms 99 times of 100, where it waited
  until the loop was done before (1.2 s). A loop that the JIT compiled so
  and that calls no function of PHP's own keeps its thread: `offload()` it.
- **It is for fiber mode.** In [isolated](isolated-mode.md) and
  [classic](classic.md) mode a thread runs one request at a time, and a
  script with one fiber has its thread to itself.

## Where a fiber is switched

A fiber gives way only where nothing but its own PHP code is under way, so
that the request that runs next finds PHP as a wait would have left it. It
is switched inside a function or a method, a closure, a generator, and the
callback of `array_map()`, `array_filter()`, `array_reduce()`,
`call_user_func()` and `iterator_to_array()`.

It is not switched, and keeps its thread until it is out again:

- inside the callback of any other C function, such as the comparison of a
  `usort()` or the callback of `preg_replace_callback()`;
- inside an autoloader, or a file that `include_once` or `require_once` is
  running;
- inside `__get()`, `__set()` and the other methods PHP calls by itself, a
  destructor, an error handler and the handler of an output buffer;
- inside a `Fiber` that your own code made;
- between two calls of PHP's own functions in a row, such as
  `json_decode()` and the `json_last_error()` after it;
- while an error or exception handler is on that the code set since its
  last wait (`set_error_handler()` around a call that warns, and
  `restore_error_handler()` after it);
- after it changed a setting of the thread's (see below), until it waits;
- on a persistent connection (`pfsockopen()`), from a read or a write
  until the code waits elsewhere, so a question and an answer that comes in
  pieces are one request's: another request that uses the connection while
  this one waits for its next piece gets a `RuntimeException`.

PHP keeps the last error of a call for the whole thread: `error_get_last()`,
`json_last_error()`, `preg_last_error()`, `libxml_get_errors()`,
`libxml_get_last_error()`, `openssl_error_string()`, `intl_get_error_code()`,
`mysqli_connect_errno()`, `socket_last_error()`, `posix_get_last_error()` and
`DateTime::getLastErrors()`. A fiber that gives way takes its own along, so
code that reads it after some work of its own, or after a branch, reads
what its own call left.

The same is true, from 0.21, of what a function keeps for its next call: the
text of `strtok()`, `http_get_last_response_headers()`, the fields of
`output_add_rewrite_var()` and the seed of `mt_srand()`. They are each
request's own across a wait too.

Settings stay the thread's, as they are across a wait: `ini_set()`,
`libxml_use_internal_errors()`, `mb_internal_encoding()`, `bcscale()`,
`date_default_timezone_set()`, `setlocale()`, `mt_srand()`. Libraries set
one for a few statements and put back what they found:

```php
$before = libxml_use_internal_errors(true);
$document = simplexml_load_string($xml);    // no wait in here
libxml_use_internal_errors($before);
```

Such a block counts on no other request running inside it, so code that
changed a setting is not switched until it waits, and the block runs in one
piece. That covers `ini_set()`, `ini_restore()`, `set_include_path()`,
`bcscale()`, the `libxml_*` switches, mbstring's and iconv's encodings,
`date_default_timezone_set()`, `setlocale()`, `mysqli_report()`,
`mt_srand()`, `srand()`, `gc_enable()` and `gc_disable()`. A call that only
reads keeps nothing, and neither does an `ini_set()`, `set_include_path()`,
`bcscale()` or `libxml_use_internal_errors()` that sets the value that is
already there.

The request pays for it itself: one that changes a setting and then
computes for long without waiting keeps its thread for that time, as it
would with slices off. Any wait ends it, a database query or an HTTP call included. Where
there is none, `Cairo\sleep(0)` after the block lets the other requests in:

```php
date_default_timezone_set($user->timezone);
Cairo\sleep(0);
$report = build($rows);                      // switched again
```

A setting that a request changes and does not put back is still the next
request's on that thread: set it at the start of each request, or put it
back.

A slice that is over while the code is inside such a place ends as soon as
the code is out of it. That matters for the short ones that a loop enters
again and again, above all `__get()`: a model's attributes are read through
it, and a loop over rows spends nearly all its time in there. Beside a
request of 43 ms that reads its rows that way, the page that waits has a
99th percentile of 11 ms (it had 81 ms when such a slice was left to end
whenever the request was next asked between two reads).

That needs PHP 8.4. PHP 8.3 cannot be asked again from inside its own
interrupt, so there such a slice still ends when the request is next asked
between two reads, which is tried every millisecond: a loop that reads
rows through `__get()` can keep its thread for a few slices.

Code that stays in such a place for long is the one kind of PHP code that
[`detectBlocking()`](blocking.md) still reports.

These places are read from PHP's own internals, and they were checked
against PHP 8.1 to 8.6. A later PHP can add a way for PHP's C code to call
PHP code that Cairo does not know of; a slice that ended there would let
another request run in the middle of that C code, which is memory
corruption on the thread. Slices stay on for every PHP version, so on a
PHP newer than 8.6, turn them off until a Cairo release says it has been
checked: `CAIRO_TIME_SLICE=0`, `cairo run --time-slice 0` or
`Config::timeSlice(0)`.

## Code that shares state between requests

Before time slices, the code between two waits ran with no other request of
its thread in between. Code could count on that for what the thread's
requests share: a static, or an object that lives longer than a request.
Now another request can run between any two statements:

```php
if (!isset(self::$clients[$key])) {
    // the slice can end here, and another request can make the client first
    self::$clients[$key] = new Client($key);
}
```

Most such code does no harm twice: a cache is filled two times. Where it
does, `Cairo\keepTurn()` gives the code its old guarantee back. The fiber
keeps its turn from that call until it next waits:

```php
use function Cairo\keepTurn;

keepTurn();
if (!isset(self::$clients[$key])) {
    self::$clients[$key] = new Client($key);
}
```

[`cairo run --race`](races.md) finds such code in statics: it logs the
lines when two requests really raced for one.

Any wait ends it, so it protects a few statements, not a transaction. Code
that goes on to compute for long after it holds its thread until then, as
all code did before.

What belongs to one request is better not shared at all: keep it on the
`Request`, in [Context values](context-values.md) or in a
[request-local static](request-local.md). The tasks of one request
(`async()`) share what their request has, and a slice can end in one of
them as in any code.

A task that `async()` starts runs at once, as before, on the slice of the
code that started it. Where that slice ends inside the new task, it is the
task that gives way, and the code that started it goes on. So a task can
begin after one that was started behind it: code that starts tasks in a
loop cannot count on them beginning in that order once the request has
computed for a whole slice.

What a request runs after its answer is sliced like the rest: what it gave
[`Context::defer()`](context.md), and the `reset` of a [pool](pools.md) as
its connection goes back. Where a slice ends there, the next request can
begin before that connection is back, and the pool opens one more for it,
as it does beside any request that still runs. So a request that has
answered has not ended yet, and code or a test that counts the connections
of requests that come one after the other can find one more.

## Choosing the slice

The same test with slices of other lengths, the median of three rounds:

| Slice | Answers in 8 s | 90th percentile | 99th percentile |
|---|---|---|---|
| 1 ms | 86,300 | 3.7 ms | 5.9 ms |
| 2 ms | 85,400 | 3.8 ms | 6.3 ms |
| 5 ms, the default | 81,400 | 4.0 ms | 8.6 ms |
| 10 ms | 75,400 | 4.7 ms | 17.5 ms |
| 20 ms | 78,500 | 5.2 ms | 37.6 ms |

The slowest answers follow the slice: a request that arrives behind a heavy
one waits for one slice at most, so a shorter slice bounds them more
tightly. The default is 5 ms all the same, because most requests of an app
compute for less than that between two waits: such a request is never
switched and runs as it did before. Choose a
shorter slice where long computations share their threads with requests
that must answer within a few milliseconds.

A slice is a millisecond at least. Where it ends just as an argument of a
call is about to be stored, and on PHP 8.3 while the code is inside one of
PHP's own functions with another call right after it, the request is asked
again a slice later and gives way then.

## With deadlines and the diagnostics

- A [deadline](context.md) is each request's own, as before: a request that
  computes past it is stopped, whether it runs then or has given way.
- [`heavyRoutes()`](heavy-routes.md) and the
  [slow request log](slow-requests.md) report what a request computed
  between two waits of its own, the slices' ends not counted.
- [`detectBlocking()`](blocking.md) reports what holds a thread: one long
  call of a C function, a blocking wait, and PHP code in a place where no
  fiber is switched. A plain loop is not reported any more, because it no
  longer holds the thread.

`examples/timeslice` in the repository has a route for each of these.

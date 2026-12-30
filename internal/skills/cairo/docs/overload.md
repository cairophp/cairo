# Overload

What Cairo does with more requests than it can run. A server that is given
three times its capacity cannot answer everyone. It can still answer as many
as it has capacity for, in good time, and that is what the settings on this
page are for. They need Cairo 0.16 or newer.

## Where requests wait

| Mode | A request waits for | Where |
|---|---|---|
| [Isolated](isolated-mode.md) and [classic](classic.md) | a free PHP thread | one queue for all threads |
| Fiber mode with `maxInFlight()` | a place among the requests in flight ([supervision](supervision.md)) | in Go |
| Fiber mode with no cap | nothing: its thread takes it as it comes, until [memory is almost full](#when-memory-is-almost-full) | the thread's inbox, behind the PHP that runs |

A request that waits costs no PHP memory. In fiber mode with no cap a thread
holds every request it was given, so cap an app whose requests compute or
hold memory with `maxInFlight()`: the settings below apply to the first two
rows.

## When memory is almost full

In fiber mode each request can have `memory_limit`
([Memory](supervision.md#memory)), and a thread runs many of them. A hundred
heavy pages at once can so want more memory than there is, and then the
system ends the whole server. From Cairo 0.21 on the requests wait before it
comes to that: once the PHP threads together have three quarters of the
container's memory (the machine's, where there is no container), a thread
that has requests under way takes the next one when one of them has ended.

```yaml
# cairo.yml
limits:
  max_total_memory: 1G   # 0: requests never wait for memory
```

A program sets it with `Config::maxTotalMemory('1G')`.

- A thread with no request always takes one, so the server never stands
  still.
- Nobody waits when the memory is something else's, such as a booted app or
  a cache in static properties: the requests have to have a quarter of the
  limit themselves.
- A request that waits is as any other: its
  [timeout](middleware.md) runs, and one whose client left is never run.
- The log says `requests wait for memory` at most once a minute. When you see
  it often, the server needs more memory, fewer PHP threads, or pages that
  use less.
- The limit counts the memory of the PHP threads. Go, opcache and PHP's code
  come on top, which is what the last quarter is for.

Measured with 200 requests at once that each hold 14 MB, 4 PHP threads on 4
CPUs: with no limit the process had 1,197 MB at its highest, with
`max_total_memory: 500M` 671 MB, and with `200M` 368 MB. All 200 were
answered each time, after 1.4, 1.8 and 2.7 s.

## The newest first, once the oldest is old

```php
Config::newestFirstAfter(0.1);   // the default; 0 keeps the order of arrival
```

Requests are served in the order they came. That is fair, and under overload
it is the worst order there is: the queue grows until its oldest request is
as old as its client's own timeout, and from then on the server spends all
its time on requests whose clients give up as the answer is made. Every
client waits its whole timeout, and almost none gets an answer.

So once the request that has waited longest has waited 0.1 s, the newest one
goes first, until the oldest is younger than that again. The clients that
just came get their answer in milliseconds, and the ones that already waited
too long, wait on: they were not going to be answered in time either way.

Not every client gives up, though. A service that calls yours, or a load
test, often waits for its answer however long it takes. So every fourth turn
stays the oldest request's, and such a client gets its answer too. Where
clients do give up while they wait, that turn would go to the one that is
about to, so each request that leaves the queue takes one turn from the
oldest: while many leave, the newest has nearly every turn.

A server that is not overloaded never has a request that waits 0.1 s, so
nothing changes there.

Measured on a server with a capacity of 250 requests a second (2 PHP
threads, 8 ms of CPU a request), given 750 a second for a minute by clients
that give up after 5 s:

| | Oldest first | Newest first after 0.1 s |
|---|---|---|
| Isolated mode: good answers a second | 89 | 252 |
| Isolated mode: median time of a good answer | 5.0 s | 10 ms |
| Fiber mode, `maxInFlight(8)`: good answers a second | 79 | 240 |
| Fiber mode, `maxInFlight(8)`: median time of a good answer | 5.0 s | 68 ms |

## A longest wait, and a 503

```php
Config::maxQueueWait(2.0);   // seconds; 0, the default, is no limit
```

A request that has waited this long is not run. Its client gets a `503` with
`Retry-After: 1` at that moment (a gRPC call gets `UNAVAILABLE`), where it
would have waited until its own timeout for nothing. A load balancer can
send the request to another server, and a client that retries knows to wait.
Set it below the timeout of your clients or of the proxy in front.

In the same test with `maxQueueWait(1.0)`: 247 good answers a second, and
the other 500 a second were refused after one second each, not left to time
out after five.

### Which value, and why set one

Newest first keeps the answers of the many quick. The few requests that
lose their place wait for one of the oldest's turns, or, where many clients
give up, for as long as the overload lasts: that is a long tail in a
latency graph (a p99 of seconds), beside a median that is as good as on a
quiet server. `maxQueueWait()` is what ends that tail. Set it on every
server that can be overloaded:

- **1 to 3 s** for pages and APIs. Nobody is helped by an answer that
  comes later, and a `503` in time can be retried or sent elsewhere.
- **Below the shortest timeout in front of the server**: the client's, the
  load balancer's, the proxy's. A request that waits longer than that is
  work for nobody.
- **Not below a burst.** A queue that empties in half a second is not
  overload. Under about ten times the time of a usual request, the limit
  refuses requests that would have been answered.

Measured with clients that wait for their answer before they send the next
request, which is how most load tests and many real callers behave: 100 of
them for 30 s against 2 PHP threads with `maxInFlight(8)`, a page of 10 ms
of CPU and a wait of 0.2 s:

| | Good answers a second | Median | 99th percentile |
|---|---|---|---|
| Newest first after 0.1 s (the default) | 78 | 0.22 s | 4.6 s |
| Order of arrival (`newestFirstAfter(0)`) | 78 | 1.30 s | 1.38 s |
| The default with `maxQueueWait(2.0)` | 77, and 40 refused a second | 0.22 s | 1.57 s |

The server answers as many either way. With such clients the order of
arrival looks fine, because a client that waits sends nothing new and the
queue cannot grow past the number of clients. Callers that keep coming
whatever the server does (browsers, other services, a queue's consumers)
are the case the first table of this page shows, and there the order of
arrival answers almost nobody. The default with a longest wait is right
for both.

## A client that leaves

A request whose client left while it waited is never run, in any mode. In
fiber mode with no cap, where a request waits in its thread's inbox, the
thread passes it over when its turn comes: in the test above such a server
gave 31 good answers a second while it still ran every request, and gives
181 now. They come late there, about as late as the client's timeout: that
is the row of the table above that the two settings do not reach, and the
reason to set `maxInFlight()`.

A request that already runs when its client leaves is told at its next
wait, which throws `Cairo\Context\Canceled` ([Context](context.md)). Code
that never waits runs to its end, or to its deadline.

## Laravel

The Laravel runtime ([cairophp/laravel](https://github.com/cairophp/laravel))
and the Octane driver ([cairophp/laravel-octane](https://github.com/cairophp/octane))
have these as settings of their own: `max_queue_wait` in `config/cairo.php`
and `--max-queue-wait` of `octane:cairo`. Newest first is on by default
there too. A page of 50 rows through Octane, on 2 PHP threads, given three
times its capacity by clients that give up after 5 s: 47 to 74 good answers
a second in the order of arrival, 258 to 307 with the newest first.

A request that already runs when its client leaves:

| Served by | What it does |
|---|---|
| Octane, isolated mode | ends at its next wait |
| Octane, fiber mode, and the runtime | runs to its end, as under PHP-FPM; with `--stop-when-client-leaves` (`stop_when_client_leaves` in `config/cairo.php`) it ends at its next wait |

Its open transaction is rolled back and nothing is logged for it. The
setting makes no difference where the server is short of CPU, which is what
the newest-first order is for. It matters where requests wait while their
clients leave: with one request in five waiting 3 s for a slow dependency
and clients that give up after 1 s, a server gave 22 good answers a second
with the setting off and 48, all there could be, with it on. Leave it off
when a request writes in several steps that belong together and are not one
transaction: it can be stopped between two of them.

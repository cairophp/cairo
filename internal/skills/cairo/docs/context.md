# Context and deadlines

`Cairo\Context::current()` (also passed to handlers) exposes the call's
deadline: `remaining()`, `deadline()`, `err()`, `throwIfDone()`. A Cairo I/O
call that is still waiting when the deadline passes throws
`Cairo\Context\DeadlineExceeded`, which becomes `DEADLINE_EXCEEDED` for gRPC
and `504` for HTTP.

Code that never waits (a CPU loop, a runaway recursion) is stopped too. When
the deadline passes, Go interrupts the request's PHP thread, and at the next
loop iteration or function call the request's fiber gets
`Context\DeadlineExceeded`, so it can clean up. If the code catches it and
carries on, 50 ms later the fiber is unwound the way `exit()` does it: catch
and `finally` blocks are skipped, destructors and what the functions passed
to [`defer()`](concurrency.md#defer) run. Only that request stops; other
fibers on the thread carry on. The same applies to its `async()` tasks.
Cairo's own runtime code is never interrupted. A single long call into C
(one huge `preg_match()` or `sort()`) runs to its end before the check.

The deadline holds whoever is still waiting for the answer. A client that
leaves ends the request at once for everything that waits (those calls throw
`Context\Canceled`), and code that never waits is stopped at the deadline
as before.

A deadline is counted on the clock that nobody sets (`CLOCK_MONOTONIC`,
which is PHP's `hrtime()`), in Go and in PHP: a request has the time it was
given, whatever happens to the time of day. Setting the system's clock while
a server runs ends no request and gives none more time: a virtual machine
that was paused and has its clock put right (Colima, Docker Desktop and WSL
do so after the host slept), a snapshot that is resumed, a time daemon or an
admin that steps the clock. `deadline()` answers a time of day, the one that
the clock has for the context's end when it is asked, and `withDeadline()`
takes one and counts what is left of it by the clock as it is then.

A fiber that the app or a library makes itself (`new Fiber`) belongs to the
request whose code resumed it, as a function that code called would. It is
stopped at that request's deadline in the same two steps, and the unwind
goes on through the code that resumed it. Such a fiber is not one that
Cairo's scheduler runs, so PHP's own waits in it (`sleep()`, a read from a
stream, a query of PDO MySQL) wait with the thread, as they do under PHP.
They end at the deadline too, with `Context\DeadlineExceeded`.

A context also ends when a [task of `go()`](concurrency.md#when-a-task-fails)
lets an exception out: the waits under the request's context then throw
`Context\TaskFailed`, whose `getPrevious()` is the task's exception.
`$ctx->err()` returns it, as it returns the other two.

And it ends when every task of the request waits for another one and nothing
can wake them any more: each wait then throws `Context\Deadlock`. See
[when tasks wait for one another](concurrency.md#when-tasks-wait-for-one-another).

A part of a request can get its own, shorter budget, as with Go's
`context.WithTimeout`:

```php
$profile = $ctx->withTimeout(0.3)->run(function () use ($client) {
    return $client->get('http://profiles/me');   // gives up after 0.3s
});

$c = $ctx->withCancel();
$task = $c->run(fn () => async(fn () => crawl($urls)));
// ...
$c->cancel();   // the crawl's waiting calls throw Context\Canceled
```

`withTimeout()`, `withDeadline()` and `withCancel()` return a child context.
It ends at its own deadline, on `cancel()`, or when the context it came from
ends. `run($fn)` makes it the current context while `$fn` runs. Every Cairo
call waiting there (HTTP, gRPC, sockets, SQL, `sleep()`, channels) then
throws when it ends, and `async()` tasks started there inherit it. The
request goes on afterwards. Only the request's own deadline stops code that
never waits. `$ctx->done()` is a channel that closes when the context ends,
for `select()`. `$ctx->value('request_id')` reads values that Go middleware
attached to the request. Values your own code stores use `Context::set()` and
`Context::get()`.

## Cleanup after the context has ended

Once a request was canceled or has passed its deadline, every call that
waits under its context throws at once. That is what ends the request
quickly, and it also refuses the cleanup a `catch` or a `finally` wants to
do on the way out: giving back a lock on another server, telling a peer
goodbye. `withoutCancel($seconds)` returns a child context that does not
end when the request does, as Go's `context.WithoutCancel()` does, with the
time the cleanup may take:

```php
try {
    $lock = $locks->take('report');
    build($report);
} finally {
    // Still reaches the lock server after a deadline or a client that left.
    $ctx->withoutCancel(2)->run(fn () => $lock->release());
}
```

It ends `$seconds` from now and keeps the values of the context it came
from. While its request runs, what it asks of Go runs under the request's
context in Go too, without its end: the values that Go's middleware set
reach it there, as they reach the request, until the request has answered. Those seconds are all that bounds the code under it: the deadline of
the request stops nothing there, a loop included, so the time must be
finite (`INF` throws a `ValueError`) and should be as short as the cleanup
needs. It is for a short step on the way out, not a way around the
deadline: the rest of the request's code is stopped as described above.
`PDO::rollBack()` needs none: Cairo runs it this way by itself (see
[A PDO transaction ends with its request](runtime-hooks.md#a-pdo-transaction-ends-with-its-request)).

### A task that goes on after its request

`withoutCancel()` is also how a task goes on once its request was answered:

```php
$http->post('/orders', function (Request $r, Context $ctx) use ($mailer): Response {
    $order = Order::from($r);
    go(fn () => $ctx->withoutCancel(30)->run(fn () => $mailer->confirm($order)));

    return Response::json($order, 201);   // does not wait for the mail
});
```

The PHP thread that the task runs on does not end before the task has:
[a stop](supervision.md#stopping-the-server) waits for it (for `--grace` at
most), and so do [a recycled thread](supervision.md) and a
[reload](reload.md). (Up to 0.20.0 a task that slept, or read a pipe, was cut
there.) That is no promise that the work is done: a process that is killed
takes it along, so what must not be lost belongs in a queue. In
[classic mode](classic.md) the thread takes its next request once the task is
over, and a script of a folder ends its tasks with the request. A task of
`Context::background()` belongs to no request, and nothing waits for it.

**Illustration: A shorter deadline for part of a request.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
$http->get('/page', function ($r, Context $ctx) {
    $short = $ctx->withTimeout(0.3);
    [$profile, $ads] = $short->run(fn () => [
        async(fn () => fetch('/profile')),  // 0.1 s
        async(fn () => fetch('/ads')),      // 2 s
    ]);
    $p = await($profile);
    try {
        $a = await($ads);
    } catch (Context\DeadlineExceeded) {
        $a = [];
    }
    return Response::json([$p, $a]);
});
```

1. Every request has a context, which carries its deadline.
2. `withTimeout(0.3)` makes a child context. The `async()` tasks started inside `run()` inherit it.
3. Both calls wait on their sockets, and the request waits for the profile.
4. The profile arrives after 0.1 s. The request goes on, and waits for the ads.
5. At 0.3 s the child context ends. The ads call is still waiting, so its wait ends too and throws `Context\DeadlineExceeded` in its own fiber.
6. The request catches it and answers without ads. Its own context was never touched.
7. Answered at 0.3 s instead of 2 s.

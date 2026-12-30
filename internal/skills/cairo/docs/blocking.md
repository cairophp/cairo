# Finding blocking code

Fibers share their PHP thread, so a request that holds it stalls every other
request on that thread: one in a blocking C call that Cairo does not hook, or
in one long call of a C function that computes (`password_hash()`, an image
resize). PHP code that computes does not hold it: with
[time slices](time-slices.md) it gives way to the thread's other requests
every 5 ms. [Blocking, in pictures](blocking-in-pictures.md) shows each case.
In development, turn on the detector:

```php
Config::detectBlocking(0.1);   // seconds a request may hold its thread without yielding
```

Go watches each request thread. When a fiber keeps its thread past the
threshold, it logs once, at its next safe point, how long it held the thread
and where it was:

```
cairo: blocking: request 5 kept its PHP thread busy for 109ms; other requests on the thread waited. At:
  /app/routes/report.php:30 in {closure}()
```

When what held the thread was a blocking call of a C extension, a second
line names the function and the extension:

```
level=WARN msg="a blocking call held the PHP thread" function=socket_read extension=sockets call=recv ms=302
```

Listing that extension with [`nonBlocking()`](nonblocking.md) makes its
waits suspend only the fiber. The extensions that Cairo
[lists by itself](nonblocking.md#extensions-that-are-listed-once-they-are-loaded)
do not show up here, unless [`blocking()`](nonblocking.md#turning-it-off)
took them off the list. The line is logged once a minute for each
function.

Calls Cairo hooks (`sleep()`, `usleep()`, curl, sockets, PDO pgsql and so on)
yield, so they are never reported. Neither are fibers that become ready at
the same moment and each run for a short time, such as ten tasks whose sleeps
end together: the thread runs them one after the other, and each is counted
from where it began. A loop of PHP code is not reported either, because it
no longer holds the thread: its fiber gives way at the end of each
[time slice](time-slices.md). It is reported where no fiber can be switched,
such as inside the comparison function of a `usort()`, and with the time
slices off (`--time-slice 0`). The check costs a timer tick in Go and nothing
in PHP until it fires. Isolated mode, which runs one request per thread, does
not report. `examples/blocking` has a comparison that computes, a long
`password_hash()`, and five routes that are not reported: four that yield
and a loop that gives way.

**Illustration: Finding code that holds the thread.** On the site this is animated; these are its code and its steps.

`server.php`:

```php
Config::detectBlocking(0.1);     // seconds

$http->get('/report', function () {
    $sum = 0;
    for ($i = 0; $i < 50_000_000; $i++) {
        $sum += $i % 7;          // never waits
    }
    return Response::json(['sum' => $sum]);
});
$http->get('/ping', fn () => Response::text('pong'));
```

1. `/report` runs a loop that never waits, so its fiber never gives the thread up.
2. A `/ping` arrives for the same thread. It is queued behind the loop: fibers share their thread.
3. Go watches the threads. When a fiber has held its thread past the threshold, Go interrupts the thread. The check costs nothing in PHP until then.
4. At its next safe point the fiber logs once how long it held the thread and where it was, and runs on.
5. The loop ends and `/ping` runs at last. Hooked waits yield, so they are never reported. Move such work to `offload()`.

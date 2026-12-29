<?php

// Overload: what a server does with more requests than it can run. They
// wait for a PHP thread (isolated and classic mode) or for a place among
// the requests in flight (maxInFlight() in fiber mode). Two settings say
// what happens there:
//
//   newestFirstAfter()  once the oldest has waited this long (0.1 s by
//                       default), the newest goes first: its client is
//                       still there, the oldest one's has most likely
//                       given up. Every fourth turn is the oldest's, as
//                       long as no client gives up
//   maxQueueWait()      a request that has waited this long is not run: a
//                       503 with Retry-After, right then (off by default)
//
// A request whose client left while it waited is never run, in any mode.
//
//     MODE=isolated MAX_QUEUE_WAIT=2 cairo run --threads 1 server.php

declare(strict_types=1);

use Cairo\Config;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

if (getenv('MODE') === 'isolated') {
    Config::concurrency('isolated');
} elseif (($inFlight = (int) getenv('MAX_IN_FLIGHT')) > 0) {
    Config::maxInFlight(requests: $inFlight);
}
if (($after = getenv('NEWEST_FIRST_AFTER')) !== false) {
    Config::newestFirstAfter((float) $after);
}
Config::maxQueueWait((float) getenv('MAX_QUEUE_WAIT'));

/** The names of the requests that began, in the order they began. */
final class Began
{
    /** @var list<string> */
    public static array $names = [];
}

$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

// Keeps its thread busy for ?ms= milliseconds, as a page that computes.
$http->get('/work', static function (Request $req): Response {
    Began::$names[] = (string) ($req->query('name') ?? '');
    $end = hrtime(true) + (int) ($req->query('ms') ?? 100) * 1_000_000;
    while (hrtime(true) < $end) {
    }
    return Response::text('done');
});

// Answers at once and then keeps its thread for ?ms= milliseconds, as code
// that runs after the answer (Context::defer(), a framework's terminate): the
// thread takes no other request meanwhile, and one that waits for a thread
// stays in the queue, where another thread can take it.
$http->get('/after', static function (Request $req): Response {
    $ms = (int) ($req->query('ms') ?? 100);
    Context::defer(static function () use ($ms): void {
        usleep($ms * 1000);
    });
    return Response::text('answered');
});

// Which requests began, in their order: one thread's, so serve this
// example with one thread to read it.
$http->get('/began', static fn (): Response => Response::json(Began::$names));

$http->serve();

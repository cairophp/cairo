<?php

// Time slices: a request that computes does not keep its PHP thread from the
// requests that share it. After 5 ms of PHP (App::timeSlice()) its fiber
// gives way to the thread's other fibers, and goes on when they have had
// their turn, with slices a quarter as long from then on.
//
//     cairo serve --threads 1 server.php
//     curl 'localhost:8080/compute?ms=1000' &   # a second of PHP
//     curl localhost:8080/quick                  # answered meanwhile
//
// With `--time-slice 0` the second request waits for the first.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Middleware;

use function Cairo\sleep;

require __DIR__ . '/places.php';
require __DIR__ . '/settings.php';
require __DIR__ . '/shared.php';
require __DIR__ . '/stretches.php';
require __DIR__ . '/traced.php';
require __DIR__ . '/turns.php';

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
if (getenv('CAIRO_TIMEOUT')) {
    // A deadline for every request: one that still computes then is stopped.
    $http->use(Middleware::timeout((float) getenv('CAIRO_TIMEOUT')));
}

// A light request: a short wait, then an answer.
$http->get('/quick', function (): Response {
    Began::$count++;
    Began::$turns++;
    sleep(0.001);
    Began::$turns++;
    return Response::text('quick');
});

// Computes for ?ms= milliseconds and answers with the number of requests
// that began on its thread meanwhile.
$http->get('/compute', fn (Request $req): Response => Response::text((string) spin((int) $req->query('ms'))));

// Work whose answer does not depend on when it ran.
$http->get('/work', fn (Request $req): Response => Response::text(work((int) $req->query('n'))));

// The same computation inside ?of=: a place where a fiber is switched (a
// function, a callback of array_map(), a generator) or one where it is not
// (a comparison of usort(), __get(), an autoloader, a file that is included
// once, an error handler, a destructor, a Fiber of the app's own).
$http->get('/inside', fn (Request $req): Response => Response::text(
    (string) inside((string) $req->query('of'), (int) $req->query('ms'))
));

// Computes for ?ms= milliseconds: how many stretches it computed in between
// the turns of other requests, and the median length of those after the
// first, in microseconds. A request that had a whole slice goes on with
// slices a quarter as long. With ?rows=1 it reads rows through __get(): a
// slice that is over inside one ends once that has returned.
$http->get('/stretches', fn (Request $req): Response => Response::text(
    stretches((int) $req->query('ms'), $req->query('rows') === '1')
));

// Asks ?addr= with the line ?say= on a persistent connection, which the
// thread's requests share, computes for ?ms= milliseconds and reads the
// answer. It is its own: no slice ends between a question on such a
// connection and the read of its answer.
$http->get('/ask', function (Request $req): Response {
    [$host, $port] = explode(':', (string) $req->query('addr'));
    $conn = pfsockopen($host, (int) $port);
    if ($conn === false) {
        return Response::text('no connection', 502);
    }
    try {
        fwrite($conn, $req->query('say') . "\n");
        spin((int) $req->query('ms'));
        return Response::text(trim((string) fgets($conn)));
    } catch (RuntimeException $e) {
        return Response::text($e->getMessage());
    }
});

// Reads a property of an object that the thread's requests share through
// __get(), for ?ms= milliseconds: the reads that went wrong, which is none
// when no slice ends where PHP is in the middle of that read.
$http->get('/shared', fn (Request $req): Response => Response::text((string) misreadHere((int) $req->query('ms'))));

// Sets an error handler for a few statements that compute, again and again
// for ?ms= milliseconds: the times it was not the one that ran, which is
// none. No slice ends while a handler that the fiber set in its turn is on.
$http->get('/guarded', fn (Request $req): Response => Response::text((string) guarded((int) $req->query('ms'))));

// Calls a closure with the result of a method as its argument, as a
// framework's container builds, for ?ms= milliseconds: how often. PHP's JIT
// compiles that in pieces, and a slice that is over between two of them
// ends a little later, where the fiber can give way.
$http->get('/builds', fn (Request $req): Response => Response::text((string) builds((int) $req->query('ms'))));

// Counts on a number that the thread's requests share, for ?ms=
// milliseconds: the times another request wrote between its read and its
// write. None with ?keep=1, where it keeps its turn from one to the other
// (Cairo\keepTurn()).
$http->get('/tally', fn (Request $req): Response => Response::text(
    (string) tally((int) $req->query('ms'), $req->query('keep') === '1')
));

// Sets a setting of the thread's (ini_set()) around a few statements that
// compute and puts back what it found, for ?ms= milliseconds: the times
// another request ran inside. None: a fiber that changed a setting keeps its
// turn until it waits. With ?same=1 it sets what is there, and is sliced.
$http->get('/setting', fn (Request $req): Response => Response::text(
    (string) setAndPutBack((int) $req->query('ms'), $req->query('same') === '1')
));
$http->get('/setting/now', fn (): Response => Response::text((string) ini_get('precision')));

// Reads an answer of 64 KiB in pieces on a persistent connection, computing
// for ?ms= milliseconds after each: whether it was its own. The fiber keeps
// its turn from a read until it waits for the next piece.
$http->get('/pieces', fn (Request $req): Response => Response::text(
    pieces((string) $req->query('addr'), (string) $req->query('tag'), (int) $req->query('ms'))
));

// Reads PHP's last error and last JSON error after computing, for ?ms=
// milliseconds: the times they were another request's. A fiber that gives
// way takes its own along.
$http->get('/errors', fn (Request $req): Response => Response::text(
    (string) lastErrors((string) $req->query('id'), (int) $req->query('ms'))
));

return $app;

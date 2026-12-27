<?php

// Cairo\Sync\Atomic and Cairo\Sync\Map: what every PHP thread of the
// server shares, by a name. A static property is one thread's; these are
// the server's.
//
//     cairo serve examples/shared/server.php
//     curl 'localhost:8080/hit'
//     curl 'localhost:8080/rate?of=EUR'

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Sync\Atomic;
use Cairo\Sync\Map;

use function Cairo\offload;
use function Cairo\sleep;

$app = new App();
if (($mode = getenv('CAIRO_MODE')) !== false && $mode !== '') {
    $app->concurrency($mode);
}
$app->threads((int) (getenv('CAIRO_THREADS') ?: 4));
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

/** A job for an offload thread, which shares what the request threads share. */
function countOnAnotherThread(int $by): int
{
    return Atomic::named('hits')->add($by);
}

// server.php runs once on every thread, so each thread counts itself here.
$thread = Atomic::named('threads')->add(1);

// A counter of the server: add() is one step, so no visit is lost between
// two threads, where `Stats::$hits++` would count each thread's own.
$http->get('/hit', static function (Request $req) use ($thread): Response {
    sleep((float) ($req->query('s') ?? 0));
    Map::named('served')->store($thread, true);
    return Response::json(['hits' => Atomic::named('hits')->add(1), 'thread' => $thread]);
});

$http->get('/hits', static fn (): Response => Response::json([
    'hits' => Atomic::named('hits')->load(),
    'threads' => Map::named('served')->count(),
]));

$http->get('/hit/offload', static fn (): Response => Response::json(['hits' => offload('countOnAnotherThread', 10)]));

// A cache of the server: the thread that asks first fills it for all of
// them. Two threads that ask at once both fetch, and loadOrStore() gives
// both the value that was stored first.
$http->get('/rate', static function (Request $req) use ($thread): Response {
    $of = (string) ($req->query('of') ?? 'EUR');
    $rates = Map::named('rates');
    $rate = $rates->load($of);
    if ($rate === null) {
        sleep(0.05);   // a call to the service that knows
        $rate = $rates->loadOrStore($of, ['of' => $of, 'rate' => 1.08, 'by' => $thread]);
    }
    return Response::json($rate + ['asked' => $thread]);
});

// A value changed by what it is now: compareAndSwap() stores only if no
// other thread stored meanwhile, so the loop loses no change.
$http->get('/visit', static function (Request $req): Response {
    $page = (string) ($req->query('page') ?? 'home');
    $visits = Map::named('visits');
    do {
        $was = $visits->loadOrStore($page, ['count' => 0]);
        $now = ['count' => $was['count'] + 1];
    } while (!$visits->compareAndSwap($page, $was, $now));
    return Response::json($now);
});

$http->get('/visits', static function (): Response {
    $all = [];
    Map::named('visits')->range(static function (int|string $page, array $visits) use (&$all): void {
        $all[$page] = $visits['count'];
    });
    ksort($all);
    return Response::json($all);
});

$http->get('/ping', static fn (): Response => Response::text('pong'));

return $app;

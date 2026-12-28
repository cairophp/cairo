<?php

// Cairo\Sync\Atomic, Cairo\Sync\Map, a Channel and the locks with a name:
// what every PHP thread of the server shares. A static property is one
// thread's, and so are `new Channel()` and `new Mutex()`; these are the
// server's.
//
//     cairo serve examples/shared/server.php
//     curl 'localhost:8080/hit'
//     curl 'localhost:8080/rate?of=EUR'
//     curl 'localhost:8080/job?n=7' 'localhost:8080/job/take'
//     curl 'localhost:8080/rebuild' 'localhost:8080/settings'

declare(strict_types=1);

use Cairo\App;
use Cairo\Channel;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Sync\Atomic;
use Cairo\Sync\Map;
use Cairo\Sync\Mutex;
use Cairo\Sync\Once;
use Cairo\Sync\Semaphore;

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

// A sum and a flag of the server: an Atomic holds a float or a bool when
// it is first asked for with one.
$http->get('/sale', static function (Request $req): Response {
    if (!Atomic::named('open', true)->load()) {
        return Response::json(['closed' => true]);
    }
    return Response::json(['revenue' => Atomic::named('revenue', 0.0)->add((float) ($req->query('price') ?? 9.5))]);
});

$http->get('/close', static fn (): Response => Response::json(['was open' => Atomic::named('open', true)->swap(false)]));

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

// A queue of the server: a request on one thread sends a job, and a request
// on whichever thread receives it. The value crosses as a copy. A channel
// that is full holds its sender back, as one of a thread does.
$http->get('/job', static function (Request $req) use ($thread): Response {
    $jobs = Channel::named('jobs', 64);
    $jobs->send(['n' => (int) $req->query('n'), 'from' => $thread]);
    return Response::json(['waiting' => count($jobs)]);
});

// The wait is the fiber's: the thread serves its other requests meanwhile,
// and a timeout ends the wait and takes no job.
$http->get('/job/take', static function (Request $req, Context $ctx) use ($thread): Response {
    $jobs = Channel::named('jobs', 64);
    try {
        $job = $ctx->withTimeout((float) ($req->query('wait') ?? 1.0))->run(static fn () => $jobs->recv());
    } catch (Context\DeadlineExceeded | Channel\Closed $e) {
        return Response::json(['none' => $e instanceof Channel\Closed ? 'closed' : 'in time', 'by' => $thread]);
    }
    return Response::json($job + ['by' => $thread]);
});

// With no capacity a send waits for its receiver, on whichever thread that
// is: the answer comes once the value was taken.
$http->get('/handover', static function (Request $req) use ($thread): Response {
    $hand = Channel::named('handover');
    if (($give = $req->query('give')) !== null) {
        $hand->send(['given' => $give, 'from' => $thread]);
        return Response::json(['taken' => true]);
    }
    return Response::json($hand->recv() + ['by' => $thread]);
});

// A closed channel still gives what it holds, to every thread.
$http->get('/jobs/close', static function (): Response {
    Channel::named('jobs', 64)->close();
    return Response::json(['closed' => Channel::named('jobs', 64)->isClosed()]);
});

/** Counts the tasks that are inside a section now, on every thread, and answers with how many it found. */
function inside(string $section, float $for, int $thread): Response
{
    $inside = Atomic::named($section)->add(1);
    sleep($for);   // the work, which waits
    Atomic::named($section)->add(-1);
    return Response::json(['inside' => $inside, 'thread' => $thread]);
}

// A section of the whole server: one task of one thread is inside at a
// time, where `new Mutex()` would let one in on each thread. The wait for
// it is the fiber's.
$http->get('/rebuild', static fn (Request $req): Response => Mutex::named('rebuild')->with(
    static fn (): Response => inside('rebuilding', (float) ($req->query('s') ?? 0.01), $thread),
));

// A limit of the whole server: so many at a time on all threads together.
$http->get('/export', static fn (Request $req): Response => Semaphore::named('exports', (int) (getenv('EXPORTS') ?: 3))->with(
    static fn (): Response => inside('exporting', (float) ($req->query('s') ?? 0.01), $thread),
));

// Once for the server: the thread that comes first loads the settings, the
// tasks of every thread wait for it, and all of them have what it loaded.
$http->get('/settings', static function () use ($thread): Response {
    $settings = Once::named('settings')->value(static function () use ($thread): array {
        sleep(0.05);   // a call to the service that has them
        return ['loads' => Atomic::named('loads')->add(1), 'by' => $thread];
    });
    return Response::json($settings + ['asked' => $thread]);
});

$http->get('/ping', static fn (): Response => Response::text('pong'));

return $app;

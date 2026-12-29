<?php

// For test/shared_locks_test.go: the ways a lock that the threads share by
// a name is left taken, and a wait for it that gives up.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Sync\Atomic;
use Cairo\Sync\Map;
use Cairo\Sync\Mutex;
use Cairo\Sync\Semaphore;
use Cairo\Sync\WaitGroup;

use function Cairo\go;
use function Cairo\offload;
use function Cairo\sleep;

$app = new App();
if (($mode = getenv('CAIRO_MODE')) !== false && $mode !== '') {
    $app->concurrency($mode);
}
$app->threads((int) (getenv('CAIRO_THREADS') ?: 2));
$thread = Atomic::named('threads')->add(1);   // each thread runs this file
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

/** A job of an offload thread: what it finds of the lock, and it ends with a permit. */
function onAnOffloadThread(): array
{
    $lock = Mutex::named('lock');
    $found = [$lock->tryLock()];
    try {
        $lock->unlock();
        $found[] = 'unlocked';
    } catch (LogicException $e) {
        $found[] = $e->getMessage();
    }
    Semaphore::named('permits', 2)->acquire();
    return $found;
}

/** Waits on an offload thread for the lock. */
function waitsOnAnOffloadThread(): string
{
    return Mutex::named('lock')->with(static fn (): string => 'locked on the offload thread');
}

$http->get('/hold', static function (Request $req): Response {
    $lock = Mutex::named('lock');
    $lock->lock();
    sleep((float) $req->query('s'));
    $lock->unlock();
    return Response::text('held');
});

// Whether the lock and both permits are free now: taken and given back.
$http->get('/free', static function (): Response {
    $lock = Mutex::named('lock');
    $permits = Semaphore::named('permits', 2);
    $free = [$lock->tryLock(), $permits->available(), $permits->tryAcquire(2)];
    if ($free[0]) {
        $lock->unlock();
    }
    if ($free[2]) {
        $permits->release(2);
    }
    return Response::json($free);
});

// A wait that gives up takes nothing, and leaves the line.
$http->get('/wait', static function (Request $req, Context $ctx): Response {
    $lock = Mutex::named('lock');
    try {
        $ctx->withTimeout((float) $req->query('for'))->run(static fn () => $lock->lock());
    } catch (Context\DeadlineExceeded) {
        return Response::text('gave up');
    }
    $lock->unlock();
    return Response::text('locked');
});

// A task that fails ends the request's wait for the lock.
$http->get('/failed', static function (): Response {
    go(static function (): void {
        sleep(0.05);
        throw new RuntimeException('a task that failed');
    });
    try {
        Mutex::named('lock')->lock();
    } catch (Context\TaskFailed $e) {
        return Response::text($e->getPrevious()?->getMessage() ?? '');
    }
    return Response::text('locked');
});

// Adds one to a value that the threads share, in two steps, 100 times.
$http->get('/add', static function () use ($thread): Response {
    for ($i = 0; $i < 100; $i++) {
        Mutex::named('sum')->with(static function (): void {
            $sum = Map::named('sums')->load('sum') ?? 0;
            if ($sum % 50 === 0) {
                sleep(0.0001);
            }
            Map::named('sums')->store('sum', $sum + 1);
        });
    }
    return Response::text((string) $thread);
});

$http->get('/sum', static fn (): Response => Response::json(Map::named('sums')->load('sum')));

// A task that ends with the lock and a permit.
$http->get('/leak', static function (): Response {
    $wg = new WaitGroup();
    $wg->go(static function (): void {
        Mutex::named('lock')->lock();
        Semaphore::named('permits', 2)->acquire();
    });
    $wg->wait();
    return Response::text('leaked');
});

// A request that ends with them: its handler returns.
$http->get('/keep', static function (): Response {
    Mutex::named('lock')->lock();
    Semaphore::named('permits', 2)->acquire(2);
    return Response::text('kept');
});

// A fatal error with the lock and the permits taken: no code of the request
// runs any more, and its PHP request is over.
$http->get('/fatal', static function (): Response {
    Mutex::named('lock')->lock();
    Semaphore::named('permits', 2)->acquire(2);
    require __DIR__ . '/twice.php';
    require __DIR__ . '/twice.php';
    return Response::text('not reached');
});

// The request has the lock, and a job on another thread finds it taken and
// may not unlock it; the permit that the job ends with is released.
$http->get('/offload', static function (): Response {
    return Response::json(Mutex::named('lock')->with(static fn (): array => offload('onAnOffloadThread')));
});

$http->get('/offload/wait', static fn (): Response => Response::text(offload('waitsOnAnOffloadThread')));

$http->get('/ping', static fn (): Response => Response::text('pong'));

return $app;

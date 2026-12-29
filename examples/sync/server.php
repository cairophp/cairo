<?php

// Cairo\Sync: a Mutex, a Semaphore, a Once and a Cond between the tasks of
// one PHP thread, as Go's sync package has them. Each thread has its own
// here, for all of its requests: Shop makes one when a request first asks.
// A lock that all threads share has a name (examples/shared).
//
//     cairo run examples/sync/server.php
//     curl 'localhost:8080/stock/take'
//     curl 'localhost:8080/limit?s=0.5'

declare(strict_types=1);

use Cairo\Config;
use Cairo\Context;
use Cairo\Context\DeadlineExceeded;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Middleware;
use Cairo\Sync\Cond;
use Cairo\Sync\Mutex;
use Cairo\Sync\Once;
use Cairo\Sync\Semaphore;
use Cairo\Sync\WaitGroup;

use function Cairo\go;
use function Cairo\sleep;

if (($mode = getenv('CAIRO_MODE')) !== false && $mode !== '') {
    Config::concurrency($mode);
}
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');
$http->use(Middleware::timeout((float) (getenv('CAIRO_TIMEOUT') ?: 5)));

/** What the thread's requests share here, as the statics of an app are shared. */
final class Shop
{
    public static int $stock = 1000;
    public static int $inside = 0;
    public static int $most = 0;
    public static int $warmed = 0;
    private static ?Mutex $lock = null;
    private static ?Semaphore $limit = null;
    private static ?Once $warm = null;

    public static function lock(): Mutex
    {
        return self::$lock ??= new Mutex();
    }

    public static function limit(): Semaphore
    {
        return self::$limit ??= new Semaphore(25);
    }

    public static function warm(): Once
    {
        return self::$warm ??= new Once();
    }
}

// Read, wait, write: without the lock, two requests read the same stock
// and one sale is lost. with() gives the lock back however the function
// ended, also when the request is stopped at its deadline.
$http->get('/stock/take', static function (Request $req): Response {
    $left = Shop::lock()->with(static function () use ($req): int {
        $stock = Shop::$stock;
        sleep((float) ($req->query('s') ?? 0.01));   // a query, a call to another service
        return Shop::$stock = $stock - 1;
    });
    return Response::json(['left' => $left]);
});

$http->get('/stock', static fn (): Response => Response::json(['left' => Shop::$stock]));

// At most 25 of these run their slow part at a time, on this thread.
$http->get('/limit', static function (Request $req): Response {
    $most = Shop::limit()->with(static function () use ($req): int {
        Shop::$most = max(Shop::$most, ++Shop::$inside);
        sleep((float) ($req->query('s') ?? 0.1));
        Shop::$inside--;
        return Shop::$most;
    });
    return Response::text($most <= 25 ? 'within' : "over: $most");
});

// The first request warms up, and those that come meanwhile wait for it.
$http->get('/warm', static function (): Response {
    Shop::warm()->do(static function (): void {
        sleep(0.05);
        Shop::$warmed++;
    });
    return Response::text('warmed ' . Shop::$warmed);
});

// A request that ends with the lock it took: by returning, by an exception,
// or at its deadline, in the middle of a try whose finally never runs.
$http->get('/leave', static function (Request $req): Response {
    Shop::lock()->lock();
    try {
        if ($req->query('how') === 'throw') {
            throw new RuntimeException('left with the lock');
        }
        if ($req->query('how') === 'deadline') {
            for ($until = hrtime(true) + 5e9; hrtime(true) < $until;) {
            }
        }
        return Response::text('left');
    } finally {
        if ($req->query('how') === 'finally') {
            Shop::lock()->unlock();
        }
    }
});

$http->get('/held', static function (): Response {
    if (!Shop::lock()->tryLock()) {
        return Response::text('locked');
    }
    Shop::lock()->unlock();
    return Response::text('free');
});

// A wait for a lock ends with the context it waits under, and the tasks
// behind it go on.
$http->get('/timeout', static function (): Response {
    $permits = new Semaphore(2);
    $said = [];
    $permits->acquire();
    $wg = new WaitGroup();
    $wg->go(static function () use ($permits, &$said): void {
        try {
            Context::current()->withTimeout(0.05)->run(static fn () => $permits->acquire(2));
            $said[] = 'both';
        } catch (DeadlineExceeded) {
            $said[] = 'gave up';
        }
    });
    $wg->go(static function () use ($permits, &$said): void {
        $permits->acquire();   // behind the task that asks for both, until that one gives up
        $said[] = 'one';
        $permits->release();
    });
    $wg->wait();
    $said[] = 'free ' . $permits->available();
    return Response::json($said);
});

// A task releases what the task that started it took for it.
$http->get('/handover', static function (): Response {
    $permits = new Semaphore(3);
    $permits->acquire(3);
    $wg = new WaitGroup();
    for ($i = 0; $i < 3; $i++) {
        $wg->go(static function () use ($permits): void {
            sleep(0.01);
            $permits->release();
        });
    }
    $wg->wait();
    return Response::text('free ' . $permits->available());
});

// The handler waits for a lock that one of its tasks holds: in classic
// mode it waits on the thread's own stack.
$http->get('/stack', static function (): Response {
    $lock = new Mutex();
    $permits = new Semaphore(2);
    $said = [];
    $wg = new WaitGroup();
    $wg->go(static function () use ($lock, $permits, &$said): void {
        $lock->lock();
        $permits->acquire(2);
        sleep(0.05);
        $said[] = 'task';
        $permits->release(2);
        $lock->unlock();
    });
    sleep(0.01);
    $lock->lock();
    $said[] = 'handler';
    $lock->unlock();
    $said[] = $permits->with(static fn (): string => 'with', 2);
    $wg->wait();
    $said[] = $lock->tryLock() ? 'free' : 'locked';
    return Response::json($said);
});

// The order of a semaphore's waits is the order they came in: the task
// that asks for three is not passed over by the one that asks for one.
$http->get('/order', static function (): Response {
    $permits = new Semaphore(3);
    $permits->acquire(2);
    $got = [];
    $wg = new WaitGroup();
    $wg->go(static function () use ($permits, &$got): void {
        $permits->acquire(3);
        $got[] = 'three';
        $permits->release(3);
    });
    $wg->go(static function () use ($permits, &$got): void {
        $permits->acquire();
        $got[] = 'one';
        $permits->release();
    });
    sleep(0.01);
    $permits->release(2);
    $wg->wait();
    return Response::json($got);
});

// A Cond: three tasks wait for work, signal() wakes one, broadcast() the
// rest. A wait that its context ended throws with the mutex not held, and
// takes no signal with it.
$http->get('/cond', static function (): Response {
    $cond = new Cond();
    $work = 0;
    $said = [];
    $wg = new WaitGroup();
    for ($i = 0; $i < 3; $i++) {
        $wg->go(static function () use ($cond, &$work, &$said): void {
            $cond->mutex->with(static function () use ($cond, &$work, &$said): void {
                while ($work === 0) {
                    $cond->wait();
                }
                $work--;
                $said[] = 'worked';
            });
        });
    }
    sleep(0.01);
    $cond->mutex->with(static function () use ($cond, &$work): void {
        $work = 1;
        $cond->signal();
    });
    sleep(0.01);
    $said[] = 'after signal';
    $cond->mutex->with(static function () use ($cond, &$work): void {
        $work = 2;
        $cond->broadcast();
    });
    $wg->wait();
    $wg->go(static function () use ($cond, &$said): void {
        try {
            Context::current()->withTimeout(0.02)->run(static fn () => $cond->mutex->with(static fn () => $cond->wait()));
        } catch (DeadlineExceeded) {
            $said[] = $cond->mutex->tryLock() ? 'gave up, unlocked' : 'gave up, locked';
            $cond->mutex->unlock();
        }
    });
    $wg->wait();
    return Response::json($said);
});

// The task that signal() woke needs the mutex again, and its time is up
// before it gets it: the signal is the next task's, so the work is done.
$http->get('/cond/late', static function (): Response {
    $cond = new Cond();
    $jobs = new SplQueue();
    $said = new ArrayObject();
    $take = static function (string $who) use ($cond, $jobs, $said): void {
        while ($jobs->isEmpty()) {
            $cond->wait();
        }
        $said[] = $who . ' did ' . $jobs->dequeue();
    };
    $worker = static function (string $who, float $limit) use ($cond, $take, $said): void {
        try {
            Context::current()->withTimeout($limit)->run(static fn () => $cond->mutex->with(static fn () => $take($who)));
        } catch (DeadlineExceeded) {
            $said[] = "$who gave up";
        }
    };
    $wg = new WaitGroup();
    $wg->go($worker, 'first', 0.05);
    $wg->go($worker, 'second', 2.0);
    $cond->mutex->with(static function () use ($cond, $jobs): void {
        $jobs->enqueue('the job');
        $cond->signal();
        sleep(0.1);
    });
    $wg->wait();
    return Response::json($said->getArrayCopy());
});

// What the classes refuse.
$http->get('/refused', static function (): Response {
    $lock = new Mutex();
    $permits = new Semaphore(2);
    $refused = [];
    foreach ([
        'unlock' => static fn () => $lock->unlock(),
        'release' => static fn () => $permits->release(),
        'none' => static fn () => $permits->acquire(0),
        'many' => static fn () => $permits->acquire(3),
        'empty' => static fn () => new Semaphore(0),
        'clone' => static fn () => clone $lock,
        'serialize' => static fn () => serialize($permits),
        'again' => static fn () => $permits->__construct(5),
    ] as $what => $try) {
        try {
            $try();
            $refused[$what] = 'allowed';
        } catch (Throwable $e) {
            $refused[$what] = $e::class;
        }
    }
    return Response::json($refused);
});

$http->get('/ping', static fn (): Response => Response::text('pong'));

$http->serve();

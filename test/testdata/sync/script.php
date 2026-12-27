<?php

// Cairo\Sync in a script of `cairo php`, for test/sync_test.go.

declare(strict_types=1);

use Cairo\Context;
use Cairo\Context\DeadlineExceeded;
use Cairo\Sync\Cond;
use Cairo\Sync\Mutex;
use Cairo\Sync\Once;
use Cairo\Sync\Semaphore;
use Cairo\Sync\WaitGroup;

use function Cairo\sleep;

$seen = new stdClass();
$seen->order = [];
$seen->inside = $seen->most = $seen->ran = 0;

$lock = new Mutex();
$wg = new WaitGroup();
for ($i = 0; $i < 4; $i++) {
    $wg->go(static function (int $i) use ($lock, $seen): void {
        $lock->lock();
        $seen->order[] = "in$i";
        sleep(0.005);
        $seen->order[] = "out$i";
        $lock->unlock();
    }, $i);
}
$wg->wait();
echo 'one at a time, in the order they came: ', implode(' ', $seen->order), "\n";

$permits = new Semaphore(3);
for ($i = 0; $i < 12; $i++) {
    $wg->go(static fn () => $permits->with(static function () use ($seen): void {
        $seen->most = max($seen->most, ++$seen->inside);
        sleep(0.005);
        $seen->inside--;
    }));
}
$wg->wait();
echo "three permits: at most {$seen->most} at a time, {$permits->available()} free after\n";

$wg->go(static function () use ($lock): void {
    $lock->lock();
});
$wg->wait();
echo 'a task that ended with the lock: ', $lock->tryLock() ? 'free again' : 'still locked', "\n";

$wg->go(static function () use ($lock): void {
    try {
        Context::current()->withTimeout(0.02)->run(static fn () => $lock->lock());
        echo "locked twice\n";
    } catch (DeadlineExceeded) {
        echo "a wait under a timeout: gave up\n";
    }
});
$wg->wait();
$lock->unlock();

try {
    $lock->with(static fn () => throw new DomainException('thrown inside'));
} catch (DomainException $e) {
    echo 'with(): ', $e->getMessage(), ', and the lock is ', $lock->tryLock() ? 'free' : 'locked', "\n";
    $lock->unlock();
}
echo 'with() returns ', $lock->with(static fn (): int => 42), "\n";

$once = new Once();
for ($i = 0; $i < 5; $i++) {
    $wg->go(static fn () => $once->do(static function () use ($seen): void {
        sleep(0.005);
        $seen->ran++;
    }));
}
$wg->wait();
$failing = new Once();
try {
    $failing->do(static fn () => throw new DomainException('once'));
} catch (DomainException $e) {
    $failing->do(static function () use ($seen): void {
        $seen->ran += 100;
    });
}
echo "once: ran {$seen->ran} time, and a function that threw has run\n";

$cond = new Cond($lock);
$seen->work = $seen->worked = 0;
for ($i = 0; $i < 3; $i++) {
    $wg->go(static fn () => $lock->with(static function () use ($cond, $seen): void {
        while ($seen->work === 0) {
            $cond->wait();
        }
        $seen->work--;
        $seen->worked++;
    }));
}
sleep(0.005);
$lock->with(static function () use ($cond, $seen): void {
    $seen->work = 1;
    $cond->signal();
});
sleep(0.005);
echo "signal(): {$seen->worked} woke, ";
$lock->with(static function () use ($cond, $seen): void {
    $seen->work = 2;
    $cond->broadcast();
});
$wg->wait();
echo "broadcast(): {$seen->worked}\n";

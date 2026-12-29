<?php

// The locks with a name in a script: what test/shared_locks_test.go wants
// printed, a line each.

declare(strict_types=1);

use Cairo\Sync\Cond;
use Cairo\Sync\Mutex;
use Cairo\Sync\Once;
use Cairo\Sync\Semaphore;
use Cairo\Sync\WaitGroup;

use function Cairo\sleep;

function thrown(callable $try): string
{
    try {
        $try();
        return 'nothing';
    } catch (Throwable $e) {
        return $e::class;
    }
}

$lock = Mutex::named('lock');
echo 'new: ', json_encode([$lock === Mutex::named('lock'), $lock->isShared(), (new Mutex())->isShared(), $lock->tryLock(), $lock->tryLock()]), "\n";
$lock->unlock();
echo 'unlocked: ', json_encode([thrown(static fn () => $lock->unlock()), $lock->with(static fn (): string => 'inside')]), "\n";

$permits = Semaphore::named('permits', 3);
$permits->acquire(2);
$some = [$permits->available(), $permits->tryAcquire(2), $permits->tryAcquire()];
$permits->release(3);
echo 'permits: ', json_encode([...$some, $permits->available(), thrown(static fn () => $permits->release()), thrown(static fn () => Semaphore::named('permits', 4))]), "\n";

// The second task waits in Go for the first, and the script's thread runs both.
$order = [];
$wg = new WaitGroup();
$wg->go(static function () use ($lock, &$order): void {
    $lock->with(static function () use (&$order): void {
        $order[] = 'first in';
        sleep(0.05);
        $order[] = 'first out';
    });
});
$wg->go(static function () use ($lock, &$order): void {
    $lock->with(static function () use (&$order): void {
        $order[] = 'second in';
    });
});
$wg->wait();
echo 'tasks: ', implode(', ', $order), "\n";

$once = Once::named('once');
$runs = 0;
$values = [
    thrown(static fn () => $once->value(static fn () => throw new RuntimeException('failed'))),
    $once->value(static function () use (&$runs): string {
        $runs++;
        return 'the script';
    }),
    $once->value(static function () use (&$runs): string {
        $runs++;
        return 'a second time';
    }),
];
Once::named('done')->do(static function () use (&$runs): void {
    $runs++;
});
Once::named('done')->do(static function () use (&$runs): void {
    $runs++;
});
echo 'once: ', json_encode([...$values, $runs, Once::named('done')->value(static fn (): string => 'after do()')]), "\n";

$local = new Once();
echo 'a thread\'s own once: ', json_encode([$local->value(static fn (): array => ['kept' => true]), $local->value(static fn (): int => 2)]), "\n";

echo 'refused: ', json_encode([
    'a cond on it' => thrown(static fn () => new Cond($lock)),
    'no name' => thrown(static fn () => Mutex::named('')),
    'no permits' => thrown(static fn () => Semaphore::named('none', 0)),
    'shared twice' => thrown(static fn () => $lock->share(0, 0)),
    'a number of its own' => thrown(static function (): void {
        $made = new Mutex();
        $made->share(0, 1 << 20);
        $made->lock();
    }),
    'cloned' => thrown(static fn () => clone $lock),
]), "\n";

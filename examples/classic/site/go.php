<?php

// go() and Cairo\Sync in a script: three lookups that each wait 0.1 s are
// done after 0.1 s, and a mutex keeps their updates of one total apart.

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Sync\Mutex;
use Cairo\Sync\WaitGroup;

use function Cairo\go;
use function Cairo\sleep;

$start = microtime(true);
$greeting = new Channel(1);
go(static fn () => $greeting->send('hello'));

$total = 0;
$lock = new Mutex();
$wg = new WaitGroup();
foreach ([5, 10, 15] as $price) {
    $wg->go(static function () use (&$total, $lock, $price): void {
        sleep(0.1);
        $lock->with(static function () use (&$total, $price): void {
            $total += $price;
        });
    });
}
$wg->wait();
echo $greeting->recv(), " $total ", (int) round((microtime(true) - $start) * 1000), "ms\n";

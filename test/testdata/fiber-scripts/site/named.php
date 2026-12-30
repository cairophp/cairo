<?php

// What Cairo keeps by a name outlives the script whose literal the name is.

use Cairo\Channel;
use Cairo\Sync\{Atomic, Map, Mutex, Once, Semaphore};

use function Cairo\{async, await, go};

if (true) {
    class Named
    {
        public string $of = 'named-of';
    }
}

$n = $_GET['n'];
$hits = Atomic::named('scripts-hits')->add(1);
Map::named('scripts-map')->store("key-$n", ['of' => 'named-value', 'n' => $n]);
$held = Mutex::named('scripts-lock')->with(function () use ($n) {
    usleep(500);
    return $n;
});
Semaphore::named('scripts-places', 3)->with(fn () => usleep(200));
$once = Once::named('scripts-once')->value(fn () => new Named());
$again = await(async(fn () => Once::named('scripts-once')->value(fn () => null)));
$jobs = Channel::named("scripts-jobs-$n", 10);
$jobs->send('named-job');
$own = new Channel(1);
go(function () use ($own) {
    usleep(500);
    $own->send('named-later');
});
echo json_encode([
    Map::named('scripts-map')->load("key-$n"), $hits > 0, $held, $once->of, $again === $once, $jobs->recv(), $own->recv(),
]), "\n";

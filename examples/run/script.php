<?php

// A script: `cairo run` runs any PHP file once, from top to bottom. What
// waits suspends only its fiber, so the tasks below wait side by side.
//
//     cairo run examples/run/script.php a b c

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Sync\WaitGroup;

use function Cairo\go;

$names = array_slice($argv, 1) ?: ['a', 'b', 'c'];
$found = new Channel(count($names));
$wg = new WaitGroup();
foreach ($names as $name) {
    $wg->go(function (string $name) use ($found): void {
        sleep(1);   // a download, a query
        $found->send("$name done");
    }, $name);
}
$start = hrtime(true);
$wg->wait();
$found->close();
foreach ($found as $line) {
    echo $line, "\n";
}
printf("%d waits of 1 s took %.0f s\n", count($names), (hrtime(true) - $start) / 1e9);

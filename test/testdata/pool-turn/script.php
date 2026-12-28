<?php

// Who gets the place of a dropped connection: the task that has waited the
// longest, and not one that asks before that task has run again.

declare(strict_types=1);

use Cairo\Pool;
use Cairo\Sync\WaitGroup;

use function Cairo\sleep;

$opened = 0;
$pool = new Pool(function () use (&$opened): string {
    sleep(0.01);
    if (++$opened === 2) {
        throw new RuntimeException('the database is not there');
    }
    return "connection $opened";
}, max: 1);

$tasks = new WaitGroup();
$tasks->go(function () use ($pool): void {
    $pool->get();
    sleep(0.05);
    $pool->discard();
    $conn = $pool->get();
    echo "the one that dropped it: $conn\n";
    $pool->put();
});
foreach (['first', 'second'] as $name) {
    $tasks->go(function () use ($pool, $name): void {
        sleep($name === 'first' ? 0.01 : 0.02);
        try {
            $conn = $pool->get();
            echo "the $name to wait: $conn\n";
            $pool->put();
        } catch (RuntimeException $e) {
            echo "the $name to wait: ", $e->getMessage(), "\n";
        }
    });
}
$tasks->wait();
echo json_encode($pool->stats()), "\n";

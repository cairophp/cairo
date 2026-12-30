<?php

declare(strict_types=1);

// A task that ticks every 10 ms, and beside(): the line of a wait of about
// 300 ms, which says "held" when the task did not tick through it.

use function Cairo\go;
use function Cairo\sleep;

$ticks = 0;
$on = true;
go(function () use (&$ticks, &$on): void {
    while ($on) {
        sleep(0.01);
        $ticks++;
    }
});

function beside(string $name, Closure $wait): void
{
    global $ticks;
    $before = $ticks;
    try {
        $result = json_encode($wait());
    } catch (Throwable $e) {
        $result = $e::class;
    }
    $held = $ticks - $before < 5 ? ' HELD EVERY TASK' : '';
    echo "$name: $result$held\n";
}

/** Starts a shell command and returns its process id. @param array<int, mixed> $pipes */
function child(string $command, array $ends = [], ?array &$pipes = null): int
{
    static $children = []; // PHP waits for a child whose resource goes
    $children[] = $child = proc_open(['sh', '-c', $command], $ends, $pipes);

    return proc_get_status($child)['pid'];
}

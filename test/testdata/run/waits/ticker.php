<?php

declare(strict_types=1);

// A task that ticks every 10 ms, and beside(): the line of a wait, which says
// "held" when the task did not tick through it. What ends a wait counts the
// ticks and not the time, so a slow machine changes nothing: later() in a
// shell command, ticked() in a task.

use function Cairo\go;
use function Cairo\sleep;

$ticks = 0;
$on = true;
$told = tempnam(sys_get_temp_dir(), 'cairo-ticks-');
go(function () use (&$ticks, &$on, $told): void {
    while ($on) {
        sleep(0.01);
        file_put_contents($told, (string) ++$ticks);
    }
    unlink($told);
});

function beside(string $name, Closure $wait, int $atLeast = 5): void
{
    global $ticks, $told;
    $ticks = 0;
    file_put_contents($told, '0');
    try {
        $result = json_encode($wait());
    } catch (Throwable $e) {
        $result = $e::class;
    }
    $held = $ticks < $atLeast ? ' HELD EVERY TASK' : '';
    echo "$name: $result$held\n";
}

/** Waits in the shell until the task has ticked, or for 2 s when it cannot. */
function later(int $ticks = 10): string
{
    global $told;

    return "n=0; until [ \"\$(cat $told)\" -ge $ticks ] 2>/dev/null || [ \$n -ge 100 ]; do n=\$((n+1)); sleep 0.02; done; ";
}

function ticked(int $until = 10): void
{
    global $ticks;
    while ($ticks < $until) {
        sleep(0.01);
    }
}

/** Starts a shell command and returns its process id. @param array<int, mixed> $pipes */
function child(string $command, array $ends = [], ?array &$pipes = null): int
{
    static $children = []; // PHP waits for a child whose resource goes
    $children[] = $child = proc_open(['sh', '-c', $command], $ends, $pipes);

    return proc_get_status($child)['pid'];
}

<?php

// Deferred calls that wait, and PHP's cycle collector: it runs while others
// wait at the end of their functions, and it runs a deferred call itself
// where the function's variables are in a cycle. PHP before 8.4 lets no
// fiber switch in a destructor, which is where a deferred call runs.

declare(strict_types=1);

use Cairo\Sync\WaitGroup;

use function Cairo\{defer, sleep};

/** An object that only the collector can free. */
function cycle(): stdClass
{
    $node = new stdClass();
    $node->self = $node;
    $node->back = static fn (): stdClass => $node;

    return $node;
}

function work(int $n): string
{
    $text = str_repeat('x', $n + 10);
    $node = cycle();
    $list = [$node, $text, [$node]];
    defer(static function () use (&$text, $node): void {
        sleep(0.001);
        $node->done = $text;
    });
    defer(sleep(...), 0.0005);

    return strtoupper($text) . count($list);
}

/** What a wait does here: it waits, or it is refused. */
function wait(): string
{
    try {
        sleep(0.001);

        return 'waited';
    } catch (FiberError | LogicException) {
        return 'refused';
    }
}

$right = 0;
for ($round = 0; $round < 10; $round++) {
    $group = new WaitGroup();
    for ($n = 0; $n < 40; $n++) {
        $group->go(static function () use ($n, &$right): void {
            $right += (int) (work($n) === str_repeat('X', $n + 10) . '3');
            if ($n % 4 === 0) {
                gc_collect_cycles();
            }
        });
    }
    $group->wait();
}
echo "collected while others waited: $right of 400 right\n";

/** @param list<string> $log */
function inACycle(array &$log): void
{
    $object = new stdClass();
    defer(static function () use ($object, &$log): void {
        array_push($log, wait(), 'ran');
    });
    $object->variables = get_defined_vars(); // the one that holds the deferred calls too
}

$log = [];
inACycle($log);
$log[] = 'left';
gc_collect_cycles();
echo 'run by the collector: ', implode(', ', $log), "\n";

final class Closer
{
    /** @param list<string> $log */
    public function __construct(private array &$log)
    {
    }

    public function __destruct()
    {
        $this->close();
    }

    private function close(): void
    {
        defer(function (): void {
            array_push($this->log, wait(), 'ran');
        });
    }
}

$log = [];
$closer = new Closer($log);
unset($closer);
echo 'under a destructor: ', implode(', ', $log), "\n";
echo 'after it: ', wait(), "\n";

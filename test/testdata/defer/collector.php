<?php

// Deferred calls that wait, and PHP's cycle collector, which runs while
// others wait at the end of their functions. The calls of an arrow function
// run in a destructor, where PHP before 8.4 lets no fiber switch, and the
// collector runs them itself where the function's variables are in a cycle.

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

/** @param list<string> $log */
function told(string $case, array $log): void
{
    echo $case, ': ', implode(', ', $log), "\n";
}

$log = [];
inACycle($log);
$log[] = 'left';
gc_collect_cycles();
told('its variables in a cycle', $log);

$late = static function () use (&$log): void {
    array_push($log, wait(), 'ran');
};
$log = [];
(static fn (): mixed => defer($late))();
$log[] = 'left';
told('an arrow function', $log);

$log = [];
(static fn (stdClass $object): array => [defer($late), $object->variables = get_defined_vars()])(new stdClass());
$log[] = 'left';
gc_collect_cycles();
told('run by the collector', $log);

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
told('under a destructor', $log);
told('after it', [wait()]);

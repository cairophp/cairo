<?php

// The ways a script ends, beside others that go on.

register_shutdown_function(function () {
    echo ' shutdown';
});

final class Held
{
    public function __destruct()
    {
        echo ' destructor';
    }
}

function deep(string $how): void
{
    $held = new Held();
    $text = str_repeat($how, 1000);
    match ($how) {
        'exit' => exit(' exit'),
        'throw' => throw new LogicException('ends-throw'),
        'undefined' => ends_undefined(),
        'user' => trigger_error('ends-user', E_USER_ERROR),
        'compile' => eval('class Held {}'),
        'memory' => memory(),
        'hard' => ini_set('memory_limit', '16M') . sprintf('%0200000000d', 1),
        'spin' => spin(),
        default => null,
    };
    echo strlen($text);
}

function memory(): void
{
    ini_set('memory_limit', '16M');
    for ($all = [];;) {
        $all[] = str_repeat('x', 100_000);
    }
}

function spin(): void
{
    while (true) {
    }
}

// Variables that only the script has: they go with it, once, however it ends.
$text = str_repeat('text', 500_000);
$list = range(1, 50);
$rows = array_fill(0, 20, ['name' => 'row ' . PHP_VERSION, 'list' => $list]);
$date = new DateTimeImmutable('2026-01-01');
$cycle = new ArrayObject();
$cycle['self'] = $cycle;
echo 'begun';
usleep(2000);
@deep($_GET['how']);

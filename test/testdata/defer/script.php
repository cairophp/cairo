<?php

// What defer() does in a script, a line for each case (test/defer_test.go
// has the lines). Every block ends with what it saw.

declare(strict_types=1);

namespace App;

use Cairo;
use Cairo\{Channel, Internal};
use Cairo\Sync\Mutex;

use function Cairo\{defer, defer as later, go, sleep};

/** @var list<string> */
$seen = [];

function saw(string $what): void
{
    $GLOBALS['seen'][] = $what;
}

function told(string $case): void
{
    echo $case, ': ', implode(', ', $GLOBALS['seen']), "\n";
    $GLOBALS['seen'] = [];
}

function ways(): string
{
    defer(saw(...), 'its name');
    later('App\saw', 'an alias');
    \Cairo\defer(fn () => saw('the whole name'));
    Cairo\defer('App\saw', 'the namespace');
    DEFER(saw(...), 'capitals');
    'Cairo\defer'('App\saw', 'a string');
    defer(fn: saw(...), what: 'named arguments');
    $args = ['spread arguments'];
    defer(saw(...), ...$args);
    saw('body');
    return 'returned';
}
saw(ways());
told('ways to write it');

function values(): void
{
    $x = 'then';
    defer(saw(...), "argument $x");
    defer(function () use (&$x) { saw("reference $x"); });
    defer(fn () => saw("arrow function $x"));
    $x = 'later';
}
values();
told('what it is given');

function thrower(): void
{
    defer(saw(...), 'cleaned');
    throw new \RuntimeException('thrown');
}
try {
    thrower();
} catch (\RuntimeException $e) {
    saw($e->getMessage() . ' on line ' . $e->getLine());
}
told('an exception');

function throwers(): void
{
    defer(fn () => throw new \LogicException('first'));
    defer(saw(...), 'the one between them ran');
    defer(fn () => throw new \LogicException('second'));
    throw new \RuntimeException('the function\'s');
}
try {
    throwers();
} catch (\Throwable $e) {
    for (; $e !== null; $e = $e->getPrevious()) {
        saw($e->getMessage());
    }
}
told('deferred calls that throw');

function twice(): void
{
    $same = new \LogicException('one object');
    defer(fn () => throw $same);
    defer(fn () => throw $same);
}
try {
    twice();
} catch (\LogicException $e) {
    saw($e->getMessage() . ($e->getPrevious() === null ? ', once' : ', chained to itself'));
}
told('the same exception twice');

function loop(): void
{
    for ($i = 0; $i < 3; $i++) {
        defer(saw(...), "turn $i");
    }
    saw('after the loop');
}
loop();
told('a loop');

function nested(): void
{
    defer(saw(...), 'function');
    (function (): void {
        defer(saw(...), 'closure');
        saw('in it');
    })();
    (fn () => [defer(saw(...), 'arrow function'), saw('in it')])();
    array_map(static function (int $n): void { defer(saw(...), "callback $n"); }, [1, 2]);
    saw('end of the body');
}
nested();
told('functions in a function');

function recursive(int $n): void
{
    defer(saw(...), "$n");
    if ($n > 0) {
        recursive($n - 1);
    }
}
recursive(3);
told('recursion');

function sometimes(bool $b): void
{
    if ($b) {
        defer(saw(...), 'deferred');
    }
    saw($b ? 'yes' : 'no');
}
sometimes(true);
sometimes(false);
told('a branch');

function numbers(): \Generator
{
    defer(saw(...), 'gone');
    yield 1;
    yield 2;
}
foreach (numbers() as $n) {
    saw("$n");
}
$left = numbers();
saw('left at ' . $left->current());
unset($left);
told('a generator');

final class Door
{
    private string $name = 'front';

    public function open(): string
    {
        defer($this->close(...));
        return "$this->name open";
    }

    private function close(): void
    {
        saw("$this->name closed");
    }

    public static function knock(): void
    {
        defer(self::answer(...), 'who is it');
        saw('knock');
    }

    private static function answer(string $words): void
    {
        saw($words);
    }

    /** A method of the app's own that has the name. */
    public function defer(callable $fn): string
    {
        return 'its own defer()';
    }

    public function own(): void
    {
        saw($this->defer(fn () => saw('never')));
    }
}
saw((new Door())->open());
Door::knock();
(new Door())->own();
(new class () {
    public function __invoke(): void
    {
        defer(saw(...), 'anonymous class');
    }
})();
told('methods');

eval('function written() { \Cairo\defer(fn () => \App\saw("deferred")); \App\saw("body"); } written();');
told('eval()');

function refused(\Closure|string $defer): string
{
    try {
        $defer(fn () => saw('never'));
    } catch (\LogicException) {
        return 'refused';
    }
    return 'taken';
}
saw(refused('Cairo\defer'));
saw(refused(defer(...)));
function notCallable(): void
{
    defer('no_such_function');
}
try {
    notCallable();
} catch (\TypeError $e) {
    saw('a TypeError on line ' . $e->getTrace()[0]['line']);
}
told('what is no deferred call');

function tasks(): void
{
    $lock = new Mutex();
    $done = new Channel();
    foreach (['one', 'two'] as $name) {
        go(function () use ($lock, $done, $name): void {
            defer($done->send(...), true);
            $lock->lock();
            defer($lock->unlock(...));
            defer(sleep(...), 0.01);   // the other task runs meanwhile, and waits for the lock
            saw($name);
        });
    }
    $done->recv();
    $done->recv();
    saw($lock->tryLock() ? 'unlocked' : 'locked');
}
tasks();
told('tasks, and a deferred call that waits');

final class Held
{
    public function __construct(private string $name)
    {
    }

    public function __destruct()
    {
        saw($this->name);
    }
}

function &holds(Held $parameter, bool $throws): string
{
    $before = new Held('set before');
    defer(saw(...), 'deferred');
    $after = new Held('set after');
    static $kept = 'returned';
    if ($throws) {
        throw new \RuntimeException('thrown');
    }
    return $kept;
}
$returned = &holds(new Held('parameter'), false);
$returned .= ' by reference';
saw(holds(new Held('parameter'), false));
told('what it holds goes after them');
try {
    holds(new Held('parameter'), true);
} catch (\RuntimeException $e) {
    saw($e->getMessage());
    unset($e);
}
told('and after an exception');

/** @return list<string> the names of the variables that code sees */
function visible(): array
{
    $mine = 1;
    defer(saw(...), 'deferred');
    return array_values(array_filter(array_keys(get_defined_vars()), static fn (string $name): bool => $name[0] !== "\0"));
}
saw(implode(' ', visible()));
told('its variables');

function leaves(): never
{
    defer(function (): void {
        saw('deferred');
        told('exit()');
    });
    exit(3);
}

defer(function (): void {
    saw('at the end of the script, after exit()');
    told('outside every function');
});
leaves();

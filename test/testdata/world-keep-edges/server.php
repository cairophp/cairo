<?php

// What Cairo\World::keep() must get right about PHP's objects, checked from
// inside: /edges answers with the checks that failed.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;
use Cairo\World;

use function Cairo\{async, await, sleep};

class Base
{
    private string $name = 'base';

    public function baseName(): string
    {
        return $this->name;
    }

    public function setBaseName(string $name): void
    {
        $this->name = $name;
    }
}

#[AllowDynamicProperties]
final class Thing extends Base
{
    private string $name = 'thing';   // a slot of its own beside the parent's private one
    public int $count = 0;
    public ?object $link = null;
    public readonly int $once;
    public mixed $any = null;

    public function name(): string
    {
        return $this->name;
    }

    public function rename(string $name): void
    {
        $this->name = $name;
    }

    public function once(int $value): void
    {
        $this->once = $value;
    }
}

/** An object of PHP's own with a declared property: the property is a world's, what it holds the thread's. */
final class Bag extends ArrayObject
{
    public string $label = 'boot';
}

/** Counts in a global, which every world shares, when it is freed. */
final class Tracked
{
    public function __construct(public ?object $ring = null)
    {
    }

    public function __destruct()
    {
        $GLOBALS['freed']++;
    }
}

/**
 * @param Closure(string, bool): void $check
 */
function edges(Thing $thing, Bag $bag, Closure $check): void
{
    $a = new World();
    $b = new World();
    $a->run(static function () use ($thing, $bag, $check): void {
        $count = &$thing->count;   // a reference with the property's type
        $count = 5;
        $thing->rename('a');
        $thing->setBaseName('base-a');
        $thing->once(1);
        try {
            $thing->once(2);
            $check('a readonly property is written once in a world', false);
        } catch (Error) {
        }
        unset($thing->any);
        $thing->link = new Tracked($thing);   // a cycle through a kept object
        $thing->dynamic = 'a';
        $bag->label = 'a';
        $bag['a'] = true;
    });
    $b->run(static function () use ($thing, $bag, $check): void {
        $check('another world starts as booted', $thing->count === 0 && $thing->name() === 'thing'
            && $thing->baseName() === 'base' && !isset($thing->once) && $thing->link === null && $bag->label === 'boot');
        $check('what one world unset is set in another', array_key_exists('any', get_object_vars($thing)));
        $check('a dynamic property is one for every world', $thing->dynamic === 'a');
        $check('what an ArrayObject holds is one for every world', isset($bag['a']));
        $thing->once(7);
        $thing->count = 2;
        $copy = clone $thing;
        $copy->count = 99;
        $check('a clone is another object', $thing->count === 2);
        $check('the cast to an array has the world\'s values', ((array) $thing)['count'] === 2);
        $seen = [];
        foreach ($thing as $key => $value) {   // builds the object's property table
            $seen[$key] = $value;
        }
        $check('iteration has the world\'s values', $seen['count'] === 2 && $seen['once'] === 7);
        $again = unserialize(serialize($thing));
        $check('serialize() has the world\'s values', $again->count === 2 && $again->once === 7 && $again->name() === 'thing');
    });
    $a->run(static function () use ($thing, $bag, $check): void {
        $check('a world finds what it left', $thing->count === 5 && $thing->name() === 'a'
            && $thing->baseName() === 'base-a' && $thing->once === 1 && $bag->label === 'a');
        $check('what a world unset stays unset there', !array_key_exists('any', get_object_vars($thing)));
        $check('the property table follows the world', !array_key_exists('any', (array) $thing) && ((array) $thing)['count'] === 5);
        $thing->count++;
        gc_collect_cycles();
        $check('the collector leaves a world\'s values', $thing->count === 6 && $thing->link instanceof Tracked);
    });
    $a->run(static function () use ($thing, $b, $check): void {
        $b->run(static fn () => $check('a world inside another', $thing->count === 2));
        $check('and back in the outer one', $thing->count === 6);
    });
    $tasks = [];
    foreach ([[$a, 6], [$b, 2], [$a, 6], [$b, 2]] as [$world, $want]) {
        $tasks[] = async(static fn (): bool => $world->run(static function () use ($thing, $want): bool {
            sleep(0.01);   // the other tasks run meanwhile, each in its world
            return $thing->count === $want;
        }));
    }
    foreach ($tasks as $i => $task) {
        $check("task $i has its world's values after a wait", await($task));
    }
    $check('outside every world the objects are as booted', $thing->count === 0 && $thing->name() === 'thing'
        && $thing->baseName() === 'base' && !isset($thing->once) && $thing->link === null && $bag->label === 'boot');

    $freed = $GLOBALS['freed'];
    unset($a, $world, $tasks, $task);
    (new World())->run(static fn () => null);
    $check('a world that is gone frees its values', $GLOBALS['freed'] === $freed + 1);

    // Objects kept later, when worlds have run already.
    $late = new Thing();
    $late->count = 3;
    $values = World::keep([$late, $late, 'no object', Suit::Hearts, static fn () => null, new ArrayObject()]);
    $check('kept later: one object\'s declared properties', $values === World::keep([]) && $values === World::keep([$late]));
    $b->run(static function () use ($late, $check): void {
        $check('kept later: a world that ran before starts with what it held', $late->count === 3);
        $late->count = 4;
    });
    $check('kept later: outside as it was', $late->count === 3);
    $b->run(static fn () => $check('kept later: the world finds what it left', $late->count === 4));
}

enum Suit
{
    case Hearts;
}

$GLOBALS['freed'] = 0;
$thing = new Thing();
$bag = new Bag();
$before = World::keep([]);
$kept = World::keep([$thing, $bag]);

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/edges', static function () use ($thing, $bag, $before, $kept): Response {
    $failed = [];
    $checks = 0;
    $check = static function (string $what, bool $ok) use (&$failed, &$checks): void {
        $checks++;
        if (!$ok) {
            $failed[] = $what;
        }
    };
    // Thing has six declared properties with its parent's, Bag one.
    $check('keep() counts the declared properties', $kept - $before === 7);
    edges($thing, $bag, $check);
    if (PHP_VERSION_ID >= 80400) {
        require_once __DIR__ . '/php84.php';
        edges84($check);
    }
    return Response::json(['failed' => $failed, 'checks' => $checks]);
});

return $app;

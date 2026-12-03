<?php

// What PHP 8.4 added to objects: property hooks, asymmetric visibility and
// lazy objects.

declare(strict_types=1);

use Cairo\World;

final class Hooked
{
    public string $title = 'boot' {
        get => strtoupper($this->title);
        set(string $value) {
            $this->title = trim($value);
        }
    }
    public private(set) int $bumps = 0;
    public string $virtual {
        get => $this->title . $this->bumps;   // no value of its own: no slot
    }

    public function bump(): void
    {
        $this->bumps++;
    }
}

/**
 * @param Closure(string, bool): void $check
 */
function edges84(Closure $check): void
{
    $hooked = new Hooked();
    $before = World::keep([]);
    $check('a virtual property is no value of a world', World::keep([$hooked]) - $before === 2);
    $a = new World();
    $a->run(static function () use ($hooked): void {
        $hooked->title = ' a ';
        $hooked->bump();
    });
    (new World())->run(static fn () => $check('hooked properties start as booted', $hooked->virtual === 'BOOT0'));
    $a->run(static fn () => $check('hooked properties are the world\'s', $hooked->virtual === 'A1'));

    // A lazy object's properties are its initializer's to fill: left alone.
    $lazy = (new ReflectionClass(Thing::class))->newLazyGhost(static function (Thing $thing): void {
        $thing->count = 1;
    });
    $before = World::keep([]);
    $check('a lazy object is left as it is', World::keep([$lazy]) === $before);
    $a->run(static fn () => $check('and initializes as ever', $lazy->count === 1));
}

<?php

// Cairo\Sync\Atomic and Map in a script: what test/shared_test.go wants
// printed, a line each.

declare(strict_types=1);

use Cairo\Sync\Atomic;
use Cairo\Sync\Map;

final class Point
{
    public function __construct(public int $x, public int $y)
    {
    }
}

function refused(callable $try): string
{
    try {
        $try();
        return 'allowed';
    } catch (LengthException | OverflowException $e) {
        return $e::class;
    }
}

$n = Atomic::named('n', 5);
echo 'atomic: ', json_encode([
    $n->load(), $n->add(2), $n->add(-3), $n->swap(10), $n->compareAndSwap(9, 1), $n->compareAndSwap(10, 11),
    Atomic::named('n', 99)->load(), Atomic::named('n') === $n, Atomic::named('other')->load(),
    Atomic::named('max', PHP_INT_MAX)->add(1) === PHP_INT_MIN,
]), "\n";

$m = Map::named('m');
$values = [
    'int' => 7, 'float' => 1.5, 'whole float' => 2.0, 'string' => "bytes \xff\x00", 'true' => true, 'false' => false,
    'null' => null, 'list' => [1, 'two', [3.0]], 'map' => ['a' => 1, 'b' => ['c' => null]], 'empty' => [],
    'object' => new Point(1, 2), 9 => 'nine',
];
$same = [];
foreach ($values as $key => $value) {
    $m->store($key, $value);
    $got = $m->load($key, 'none');
    $same[] = (is_object($value) ? $got == $value && $got !== $value : $got === $value) ? 'same' : "$key differs";
}
echo 'values: ', implode(' ', array_unique($same)), ', ', $m->count(), " keys\n";

echo 'keys: ', json_encode([$m->load('9'), $m->load(9), $m->load('09', 'none'), $m->load('missing'), $m->load('missing', 'none'), $m->load('null', 'none')]), "\n";

$first = $m->loadOrStore('once', 'first', $loaded);
$second = $m->loadOrStore('once', 'second', $again);
echo 'loadOrStore: ', json_encode([$first, $loaded, $second, $again]), "\n";

echo 'swap: ', json_encode([$m->swap('s', 1, 'none'), $m->swap('s', 2), $m->load('s')]), "\n";

echo 'compare: ', json_encode([
    $m->compareAndSwap('s', 2.0, 3), $m->compareAndSwap('s', '2', 3), $m->compareAndSwap('s', 2, 3),
    $m->compareAndSwap('nothing', null, 1), $m->compareAndSwap('map', ['b' => ['c' => null], 'a' => 1], 0),
    $m->compareAndSwap('map', ['a' => 1, 'b' => ['c' => null]], 0), $m->compareAndSwap('object', new Point(1, 2), new Point(3, 4)),
    $m->load('object')->x, $m->compareAndDelete('s', 2), $m->compareAndDelete('s', 3), $m->load('s', 'gone'),
]), "\n";

echo 'delete: ', json_encode([$m->loadAndDelete('int'), $m->loadAndDelete('int', 'none'), $m->delete('float'), $m->load('float', 'none')]), "\n";

$walked = [];
$m->range(static function (int|string $key, mixed $value) use (&$walked) {
    $walked[] = $key;
    return count($walked) < 3 ? null : false;
});
$all = [];
Map::named('two')->store('b', 2);
Map::named('two')->store('a', 1);
Map::named('two')->range(static function (int|string $key, mixed $value) use (&$all): void {
    $all[$key] = $value;
});
ksort($all);
echo 'range: stopped after ', count($walked), ', all of another ', json_encode($all), "\n";

$before = $m->count();
$m->clear();
echo 'clear: ', $before, ' keys, then ', $m->count(), ', and the other map still has ', Map::named('two')->count(), "\n";

$mib = str_repeat('x', 1 << 20);
$full = refused(static function () use ($m): void {
    for ($i = 0; $i < 70; $i++) {
        $m->store("k$i", str_repeat('x', 1000000));
    }
});
$kept = $m->count();
$m->clear();
echo 'limits: ', json_encode([
    'no name' => refused(static fn () => Atomic::named('')),
    'long name' => refused(static fn () => Map::named(str_repeat('n', 256))),
    'name of 255' => refused(static fn () => Map::named(str_repeat('n', 255))),
    'value' => refused(static fn () => $m->store('big', $mib)),
    'key' => refused(static fn () => $m->store($mib, 1)),
    'compared' => refused(static fn () => $m->compareAndSwap('k', 1, $mib)),
    'full' => $full,
    'kept' => $kept,
    'room again' => refused(static fn () => $m->store('after', str_repeat('x', 1000000))),
    'names' => refused(static function (): void {
        for ($i = 0; $i < 1100; $i++) {
            Atomic::named("a$i");
        }
    }),
    'a name that is there' => refused(static fn () => Atomic::named('a5')->add(1)),
    'maps have their own' => refused(static fn () => Map::named('one more')),
]), "\n";

try {
    $m->store('fn', static fn () => 1);
} catch (Exception $e) {
    echo 'a closure: ', $e->getMessage(), "\n";
}

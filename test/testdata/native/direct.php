<?php

// For checks.php: a native function called as the PHP function it is
// (probe.sum is Native\Probe\sum()). Its answers are those of
// Cairo\Native::call(), by position and by name, PHP checks the count and
// the types of the arguments as for any function, and it is a function
// to everything that takes one: a closure, a callable string, reflection.

declare(strict_types=1);

use Cairo\Native;
use Cairo\NativeException;

use function Native\Probe\sum;

require_once __DIR__ . '/direct_weak.php';
require_once __DIR__ . '/direct_edges.php';

/**
 * @return array<string, ?string>
 */
function native_direct_way(): array
{
    $out = [];
    $parts = [native_direct_alike(), native_direct_numbers(), native_direct_refused(), native_direct_callables(),
        native_direct_reflection(), native_direct_packing(), native_direct_weak(), native_direct_edges()];
    foreach ($parts as $part) {
        foreach ($part as $name => $problem) {
            $out["its own function: $name"] = $problem;
        }
    }
    return $out;
}

/** The PHP function of the native function registered as $name. */
function native_php_name(string $name): string
{
    $words = explode('.', $name);
    $last = array_pop($words);
    $parts = array_map(fn (string $word): string => str_replace('_', '', ucwords($word, '_')), $words);
    return implode('\\', ['Native', ...$parts, $last]);
}

/** What a call of $function does, as native_thrown() says it of Native::call(). */
function native_direct_thrown(callable $function, mixed ...$args): string
{
    try {
        return 'returned ' . var_export($function(...$args), true);
    } catch (NativeException $e) {
        return $e->kind . ': ' . $e->getMessage();
    } catch (Throwable $e) {
        return get_class($e) . ': ' . $e->getMessage();
    }
}

/**
 * Whatever is passed, a function answers as Native::call() does with the
 * same arguments in an array: the same value or the same failure, by
 * position and by name, for the quick function and the one that waits.
 *
 * @return array<string, ?string>
 */
function native_direct_alike(): array
{
    $order = ['id' => 7, 'total' => 9.5, 'paid' => true, 'note' => "a\0b", 'blob' => "\xff\0", 'tags' => ['a', 'b'],
        'labels' => ['k' => 'v'], 'lines' => [['sku' => 'x', 'qty' => 2]]];
    $eight = ['a' => 1.0, 'b' => 2.5, 'c' => -3.0, 'd' => 4.0, 'e' => 5.0, 'f' => 6.25, 'g' => 7.0, 'h' => 8.0];
    $cairo = ['lat' => 30.0444, 'lng' => 31.2357];
    $calls = [
        'sum' => ['probe.sum', ['a' => 1, 'b' => 2, 'twice' => false]],
        'sum of the ends' => ['probe.sum', ['a' => PHP_INT_MAX, 'b' => PHP_INT_MIN, 'twice' => true]],
        'sum past the end' => ['probe.sum', ['a' => PHP_INT_MAX, 'b' => 1, 'twice' => false]],
        'sum that fails with a kind' => ['probe.sum', ['a' => 1, 'b' => 2, 'twice' => true, 'how' => 1]],
        'sum that fails at length' => ['probe.sum', ['a' => 1, 'b' => 2, 'twice' => true, 'how' => 2]],
        'sum that panics' => ['probe.sum', ['a' => 1, 'b' => 2, 'twice' => true, 'how' => 3]],
        'scale' => ['probe.scale', ['value' => 1.5, 'by' => 4.0]],
        'scale with integers' => ['probe.scale', ['value' => 3, 'by' => 2, 'halve' => true]],
        'scale of NAN' => ['probe.scale', ['value' => NAN, 'by' => 1.0]],
        'scale of INF' => ['probe.scale', ['value' => INF, 'by' => -1.0]],
        'scale of minus zero' => ['probe.scale', ['value' => -0.0, 'by' => 1.0]],
        'same' => ['probe.same', ['a' => 0.1 + 0.2, 'b' => 0.3]],
        'same, an integer and a float' => ['probe.same', ['a' => 2, 'b' => 2.0]],
        'eight' => ['probe.eight', $eight],
        'nine' => ['probe.nine', $eight + ['i' => 9.5]],
        'a name of two words' => ['user_profile.is_adult', ['age' => 18]],
        'a struct' => ['probe.typed', $order + ['coupon' => 'TEN', 'extra' => 'more']],
        'a struct without its last fields' => ['probe.typed', $order],
        'a failure with a kind' => ['probe.fail', ['how' => 'kind']],
        'a plain failure' => ['probe.fail', ['how' => 'plain']],
        'a long failure' => ['probe.fail', ['how' => 'long']],
        'a panic' => ['probe.fail', ['how' => 'panic']],
        'no failure' => ['probe.fail', ['how' => 'fine']],
        'a long result' => ['probe.big', ['bytes' => 5000]],
        'the example' => ['geo.distance', ['from' => $cairo, 'to' => ['lat' => 31.2001, 'lng' => 29.9187]]],
        'the example out of range' => ['geo.distance', ['from' => $cairo, 'to' => ['lat' => 100.0, 'lng' => 0.0]]],
    ];
    $out = [];
    foreach ($calls as $what => [$name, $args]) {
        $want = native_thrown($name, $args);
        $function = native_php_name($name);
        $ways = ['by name' => [$function, $args], 'by position' => [$function, array_values($args)]];
        if (function_exists($function . '_later')) {
            $ways['waiting, by name'] = [$function . '_later', $args];
            $ways['waiting, by position'] = [$function . '_later', array_values($args)];
        }
        foreach ($ways as $way => [$callable, $passed]) {
            // A panic names its function, which the two of a pair differ in.
            $got = str_replace("fn:{$name}_later", "fn:$name", native_direct_thrown($callable, ...$passed));
            $out["$what, $way"] = $got === $want ? null : substr($got, 0, 150) . ' | Native::call(): ' . substr($want, 0, 150);
        }
    }
    return $out;
}

/**
 * Numbers and bools cross as they are, with nothing packed: the values
 * at the ends of their ranges, a parameter that is left out, and a call
 * after one that failed.
 *
 * @return array<string, ?string>
 */
function native_direct_numbers(): array
{
    $checks = [
        'an addition' => fn () => sum(1, 2, false) === 3,
        'the smallest integer' => fn () => sum(PHP_INT_MIN, 0, false) === PHP_INT_MIN,
        'the largest integer' => fn () => sum(0, PHP_INT_MAX, false) === PHP_INT_MAX,
        'arguments by name in another order' => fn () => sum(twice: true, b: 2, a: 1) === 6,
        'a float' => fn () => \Native\Probe\scale(1.5, 4.0) === 6.0,
        'NAN' => fn () => is_nan(\Native\Probe\scale(NAN, 1.0)),
        'INF' => fn () => \Native\Probe\scale(INF, -1.0) === -INF,
        'minus zero' => fn () => var_export(\Native\Probe\scale(-0.0, 1.0), true) === '-0.0',
        'an integer for a float' => fn () => \Native\Probe\scale(3, 2) === 6.0,
        'the last parameter passed' => fn () => \Native\Probe\scale(1.5, 4.0, true) === 3.0,
        'and left out in the next call' => fn () => \Native\Probe\scale(1.5, 4.0) === 6.0,
        'null for a parameter that may be left out' => fn () => \Native\Probe\scale(1.5, 4.0, null) === 6.0,
        'a parameter skipped by name' => fn () => \Native\Probe\sum(a: 4, b: 5, twice: false, how: null) === 9,
        'a bool' => fn () => \Native\Probe\same(1.0, 1.0) === true && \Native\Probe\same(1.0, 2.0) === false,
        'eight parameters in their order' => fn () => \Native\Probe\eight(1.0, 1.0, 1.0, 1.0, 1.0, 1.0, 1.0, 10.0) === 108.0,
        'nine parameters, which are packed' => fn () => \Native\Probe\nine(1.0, 1.0, 1.0, 1.0, 1.0, 1.0, 1.0, 1.0, 10.0) === 126.0,
        'a namespace of two words' => fn () => \Native\UserProfile\is_adult(18) && !\Native\UserProfile\is_adult(17),
        'a function that waits' => fn () => \Native\Probe\wait(1) === 'waited' && \Native\Probe\wait(ms: 1) === 'waited',
        'a function that takes the array' => fn () => \Native\Probe\echo(['x' => [1, 2]]) === ['x' => [1, 2]] && \Native\Probe\echo() === []
            && \Native\Probe\echo_later(args: ['y' => 1]) === ['y' => 1],
    ];
    $out = [];
    foreach ($checks as $what => $check) {
        try {
            $out[$what] = $check() ? null : 'is not so';
        } catch (Throwable $e) {
            $out[$what] = get_class($e) . ': ' . $e->getMessage();
        }
    }
    foreach ([1 => 'overflow: too large to add', 2 => 'error: ' . str_repeat('e', 5000), 3 => 'internal: internal error in fn:probe.sum'] as $how => $want) {
        $got = native_direct_thrown('Native\Probe\sum', 1, 2, false, $how);
        $out["numbers that fail ($how)"] = $got === $want ? null : substr($got, 0, 200);
        $out["a call after it ($how)"] = sum(20, 22, false) === 42 ? null : 'failed';
    }
    return $out;
}

/**
 * PHP checks a call as it checks any function's: how many arguments,
 * their types where types are strict, and their names.
 *
 * @return array<string, ?string>
 */
function native_direct_refused(): array
{
    $refused = [
        'too few arguments' => [fn () => sum(1), ArgumentCountError::class, 'expects at least 3 arguments, 1 given'],
        'too many arguments' => [fn () => sum(1, 2, false, 0, 5), ArgumentCountError::class, 'expects at most 4 arguments, 5 given'],
        'a string for an integer' => [fn () => sum('1', 2, false), TypeError::class,
            'Native\Probe\sum(): Argument #1 ($a) must be of type int, string given'],
        'a float for an integer' => [fn () => sum(1, 2.5, false), TypeError::class, 'Argument #2 ($b) must be of type int, float given'],
        'an integer for a bool' => [fn () => sum(1, 2, 1), TypeError::class, 'Argument #3 ($twice) must be of type bool, int given'],
        'a string for a parameter that may be left out' => [fn () => sum(1, 2, false, 'x'), TypeError::class,
            'Argument #4 ($how) must be of type ?int, string given'],
        'null for a number' => [fn () => sum(null, 2, false), TypeError::class, 'must be of type int, null given'],
        'a string for a float' => [fn () => \Native\Probe\scale('x', 1.0), TypeError::class, 'must be of type float, string given'],
        'an integer for a string' => [fn () => \Native\Probe\fail(5), TypeError::class, 'must be of type string, int given'],
        'a string for a struct' => [fn () => \Native\Geo\distance('here', []), TypeError::class, 'must be of type object|array, string given'],
        'null for a struct' => [fn () => \Native\Geo\distance(null, []), TypeError::class, 'must be of type object|array, null given'],
        'an array for a number, where the function waits' => [fn () => \Native\Probe\sum_later([], 2, false), TypeError::class,
            'Native\Probe\sum_later(): Argument #1 ($a) must be of type int, array given'],
        'a name no parameter has' => [fn () => sum(a: 1, b: 2, twice: false, nope: 1), Error::class, 'Unknown named parameter $nope'],
        'a parameter passed twice' => [fn () => sum(1, 2, false, a: 5), Error::class, 'Named parameter $a overwrites previous argument'],
        'a parameter that is missing among the names' => [fn () => sum(a: 1, twice: true), ArgumentCountError::class, 'Argument #2 ($b) not passed'],
        'a string for the array' => [fn () => \Native\Probe\echo('text'), TypeError::class, 'Argument #1 ($args) must be of type array, string given'],
        'null for the array' => [fn () => \Native\Probe\echo(null), TypeError::class, 'must be of type array, null given'],
        'two arrays' => [fn () => \Native\Probe\echo([], []), ArgumentCountError::class, 'expects at most 1 argument, 2 given'],
        'a function that the binary has not' => [fn () => \Native\Probe\nope(1), Error::class, 'Call to undefined function Native\Probe\nope()'],
    ];
    $out = [];
    foreach ($refused as $what => [$run, $class, $message]) {
        try {
            $out[$what] = 'was taken: ' . var_export($run(), true);
        } catch (Throwable $e) {
            $out[$what] = get_class($e) === $class && str_contains($e->getMessage(), $message) ? null : get_class($e) . ': ' . $e->getMessage();
        }
    }
    $out['a call after them'] = sum(1, 2, false) === 3 ? null : 'failed';
    return $out;
}

/**
 * It is a function to everything of PHP's that takes one.
 *
 * @return array<string, ?string>
 */
function native_direct_callables(): array
{
    $closure = sum(...);
    $ways = [
        'a first-class callable' => fn () => $closure(1, 2, false),
        'a first-class callable, by name' => fn () => $closure(b: 2, twice: false, a: 1),
        'Closure::fromCallable()' => fn () => Closure::fromCallable('Native\Probe\sum')(1, 2, twice: false),
        'a closure of the one that waits' => fn () => (\Native\Probe\sum_later(...))(1, 2, false),
        'call_user_func()' => fn () => call_user_func('Native\Probe\sum', 1, 2, false),
        'call_user_func_array() with names' => fn () => call_user_func_array('\Native\Probe\sum', ['b' => 2, 'a' => 1, 'twice' => false]),
        'a name in another case' => fn () => \NATIVE\probe\SUM(1, 2, false),
        'reflection' => fn () => (new ReflectionFunction('Native\Probe\sum'))->invoke(1, 2, false),
        'reflection with names' => fn () => (new ReflectionFunction('Native\Probe\sum'))->invokeArgs(['twice' => false, 'a' => 1, 'b' => 2]),
        'array_map()' => fn () => array_sum(array_map('Native\Probe\sum', [1, 0], [1, 1], [false, false])),
        'a spread' => fn () => sum(...[1, 2, false]),
    ];
    $out = [];
    foreach ($ways as $way => $run) {
        $got = native_direct_thrown($run);
        $out[$way] = $got === 'returned 3' ? null : $got;
    }
    $out['function_exists()'] = function_exists('Native\Geo\distance') && function_exists('native\geo\DISTANCE')
        && !function_exists('Native\geo\nope') && !function_exists('Native\distance') ? null : 'is wrong';
    return $out;
}

/**
 * Reflection has its parameters, by the fields of the function's argument.
 *
 * @return array<string, ?string>
 */
function native_direct_reflection(): array
{
    $signature = function (string $function): string {
        $f = new ReflectionFunction($function);
        $params = array_map(function (ReflectionParameter $p): string {
            $default = $p->isDefaultValueAvailable() ? ' = ' . json_encode($p->getDefaultValue()) : '';
            return $p->getType() . ' $' . $p->getName() . $default;
        }, $f->getParameters());
        return ($f->isInternal() ? '' : 'not internal ') . $f->getName() . '(' . implode(', ', $params) . '): ' . $f->getReturnType()
            . ' needs ' . $f->getNumberOfRequiredParameters();
    };
    $want = [
        'Native\Geo\distance' => 'Native\Geo\distance(object|array $from, object|array $to): float needs 2',
        'Native\Probe\sum' => 'Native\Probe\sum(int $a, int $b, bool $twice, ?int $how = null): int needs 3',
        'Native\Probe\scale_later' => 'Native\Probe\scale_later(float $value, float $by, ?bool $halve = null): float needs 2',
        'Native\Probe\typed' => 'Native\Probe\typed(int $id, float $total, bool $paid, string $note, ?string $blob, object|array|null $tags, '
            . 'object|array|null $labels, object|array|null $lines, ?string $coupon = null, ?string $extra = null): array needs 8',
        'Native\Probe\echo' => 'Native\Probe\echo(array $args = []): mixed needs 0',
        'Native\Probe\raw' => 'Native\Probe\raw(array $args = []): mixed needs 0',
        'Native\UserProfile\is_adult' => 'Native\UserProfile\is_adult(int $age): bool needs 1',
    ];
    $out = [];
    foreach ($want as $function => $is) {
        $got = native_direct_thrown($signature, $function);
        $out["the signature of $function"] = $got === 'returned ' . var_export($is, true) ? null : $got;
    }
    return $out;
}

/**
 * The arguments are packed from the call itself, and packing an object
 * runs PHP code as it does for Native::call(): a call from there, an
 * exception, a fiber that is suspended in the middle.
 *
 * @return array<string, ?string>
 */
function native_direct_packing(): array
{
    $typed = fn (mixed $tags, string $note = 'n'): mixed => \Native\Probe\typed(1, 2.0, true, $note, null, $tags, null, null);
    $out = [];
    $got = native_direct_thrown(fn () => $typed(new NativePacked(fn () => [\Native\Probe\big(3), (string) sum(1, 2, false),
        \Native\Probe\typed(id: 9, total: 0.0, paid: false, note: str_repeat('m', 3000), blob: null, tags: null, labels: null, lines: null)['note']]))['tags']);
    $out['calls while a call packs'] = $got === 'returned ' . var_export(['xxx', '3', str_repeat('m', 3000)], true) ? null : substr($got, 0, 300);

    $got = native_direct_thrown(fn () => $typed(new NativePacked(fn () => throw new DomainException('while packing'))));
    $out['an exception while packing'] = $got === 'DomainException: while packing' ? null : $got;
    $out['a call after it'] = $typed(['t'])['tags'] === ['t'] ? null : 'failed';

    $fiber = new Fiber(fn () => $typed(new NativePacked(fn () => [Fiber::suspend('packing')]), str_repeat('f', 1000)));
    $at = $fiber->start();
    $between = $typed(['between'], str_repeat('g', 3000));
    $fiber->resume('resumed');
    $got = $fiber->getReturn();
    $out['a fiber suspended while it packs'] = $at === 'packing' && $between['note'] === str_repeat('g', 3000) && $between['tags'] === ['between']
        && $got['note'] === str_repeat('f', 1000) && $got['tags'] === ['resumed'] ? null : substr(var_export($got, true), 0, 300);

    foreach ([65_000, 70_000, 300_000, 3] as $i => $bytes) {
        $out["a string of $bytes bytes ($i)"] = $typed(null, str_repeat(chr(65 + $i), $bytes))['note'] === str_repeat(chr(65 + $i), $bytes) ? null : 'came back changed';
    }
    $got = \Native\Geo\distance((object) ['lat' => 30.0444, 'lng' => 31.2357], new ArrayObject(['lat' => 31.2001, 'lng' => 29.9187]));
    $out['objects for structs'] = $got === Native::call('geo.distance', ['from' => ['lat' => 30.0444, 'lng' => 31.2357], 'to' => ['lat' => 31.2001, 'lng' => 29.9187]])
        ? null : var_export($got, true);
    return $out;
}

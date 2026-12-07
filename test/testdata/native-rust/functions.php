<?php

// For checks.php: a Rust function as the PHP function it is (rprobe.sum
// is Native\Rprobe\sum()). Numbers alone cross with nothing packed, and
// answer as the packed call does; PHP checks the count and the types of
// the arguments as for any function; and a function that waits has the
// context of its call.

declare(strict_types=1);

use Cairo\Native;

use function Cairo\async;
use function Cairo\await;
use function Native\Rprobe\add;
use function Native\Rprobe\context;
use function Native\Rprobe\half;
use function Native\Rprobe\nothing;
use function Native\Rprobe\small;
use function Native\Rprobe\sum;
use function Native\Rprobe\wait;

/**
 * @return array<string, ?string>
 */
function rust_numbers(): array
{
    $out = [];
    $out['floats'] = rust_is(sum(1.5, 2.25, -3.0, 1e300), 1.5 + 2.25 - 3.0 + 1e300);
    $out['floats, packed'] = rust_is(Native::call('rprobe.sum', ['a' => 1.5, 'b' => 2.25, 'c' => -3.0, 'd' => 1e300]), sum(1.5, 2.25, -3.0, 1e300));
    $out['integers for floats'] = rust_is(sum(1, 2, 3, 4), 10.0);
    $out['by name'] = rust_is(sum(d: 4.0, c: 3.0, b: 2.0, a: 1.0), 10.0);
    $out['not a number'] = is_nan(sum(NAN, 1.0, 1.0, 1.0)) && is_nan(Native::call('rprobe.sum', ['a' => NAN, 'b' => 1, 'c' => 1, 'd' => 1])) ? null : 'NAN did not come back';
    $out['infinity'] = rust_is(sum(INF, 1.0, 1.0, 1.0), INF);
    $out['integers'] = rust_is(add(PHP_INT_MAX, PHP_INT_MIN), -1);
    $out['integers, packed'] = rust_is(Native::call('rprobe.add', ['a' => PHP_INT_MAX, 'b' => PHP_INT_MIN]), -1);
    $out['a failure of numbers'] = rust_is(rust_thrown('Native\Rprobe\add', PHP_INT_MAX, 1), 'overflow: the sum is no 64-bit integer');
    $out['a bool'] = rust_is([small(200, true), small(200, false), small(100, true)], [true, false, false]);
    $out['a bool, packed'] = rust_is(Native::call('rprobe.small', ['n' => 200, 'on' => true]), true);
    foreach ([300, -1, PHP_INT_MAX] as $n) {
        $out["$n for a u8"] = rust_is(rust_thrown('Native\Rprobe\small', $n, true), rust_called('rprobe.small', ['n' => $n, 'on' => true]));
        $out["$n for a u8 is refused"] = str_starts_with(rust_thrown('Native\Rprobe\small', $n, true), 'arguments: ') ? null : rust_thrown('Native\Rprobe\small', $n, true);
    }
    $out['a result that may be null'] = rust_is([half(10), half(7), half(9, 3), half(9, null), half(by: 5, n: 10), half(1, 0)], [5, null, 3, null, 2, null]);
    $out['a result that may be null, packed'] = rust_is(Native::call('rprobe.half', ['n' => 10]), 5);
    $out['nothing in, nothing out'] = rust_is([nothing(), Native::call('rprobe.nothing')], [null, null]);
    return $out;
}

/**
 * @return array<string, ?string>
 */
function rust_functions(): array
{
    $out = [];
    $refused = [
        'a string for an int' => [fn () => add('2', 3), 'TypeError: Native\Rprobe\add(): Argument #1 ($a) must be of type int, string given'],
        'a float for an int' => [fn () => add(1.5, 3), 'TypeError: Native\Rprobe\add(): Argument #1 ($a) must be of type int, float given'],
        'null for an int' => [fn () => add(null, 3), 'TypeError: Native\Rprobe\add(): Argument #1 ($a) must be of type int, null given'],
        'an int for a bool' => [fn () => small(1, 1), 'TypeError: Native\Rprobe\small(): Argument #2 ($on) must be of type bool, int given'],
        'too few' => [fn () => add(1), 'ArgumentCountError: Native\Rprobe\add() expects exactly 2 arguments, 1 given'],
        'too many' => [fn () => add(1, 2, 3), 'ArgumentCountError: Native\Rprobe\add() expects exactly 2 arguments, 3 given'],
        'an unknown name' => [fn () => add(a: 1, c: 2), 'Error: Unknown named parameter $c'],
        'an argument for none' => [fn () => nothing(1), 'ArgumentCountError: Native\Rprobe\nothing() expects exactly 0 arguments, 1 given'],
    ];
    foreach ($refused as $name => [$call, $want]) {
        $out[$name] = rust_is(rust_thrown($call), $want);
    }
    // A function to everything that takes one.
    $out['a closure'] = rust_is(add(...)(20, 22), 42);
    $out['a callable string'] = rust_is(array_map('Native\Rprobe\add', [1, 2], [10, 20]), [11, 22]);
    // Bytes that are no UTF-8, for a type that asks serde for bytes.
    $out['bytes'] = rust_is(\Native\Rprobe\blob("\xff\x00\xfe"), ['bytes' => 3, 'data' => "\xff\x00\xfe"]);
    $out['bytes by name'] = rust_is(Native::call('rprobe.blob', ['data' => "\x80"]), ['bytes' => 1, 'data' => "\x80"]);
    $out['call_user_func'] = rust_is(call_user_func_array('Native\Rprobe\half', ['n' => 8, 'by' => 4]), 2);
    $signatures = [
        'sum' => 'float $a, float $b, float $c, float $d: float',
        'add' => 'int $a, int $b: int',
        'small' => 'int $n, bool $on: bool',
        'half' => 'int $n, ?int $by = null: ?int',
        'nothing' => ': mixed',
        'blob' => 'string $data: mixed',
        'big' => 'int $bytes: string',
        'fail_later' => 'string $how: string',
        'typed' => 'int $id, float $total, bool $paid, string $note, mixed $status, object|array $tags, object|array $labels, object|array $lines, ?string $coupon = null: mixed',
        'same' => 'array $args = []: mixed',
        'wait' => 'int $ms: string',
    ];
    foreach ($signatures as $name => $want) {
        $function = new ReflectionFunction("Native\\Rprobe\\$name");
        $params = array_map(fn (ReflectionParameter $p): string => $p->getType() . ' $' . $p->getName()
            . ($p->isOptional() ? ' = ' . var_export($p->getDefaultValue(), true) : ''), $function->getParameters());
        $got = implode(', ', $params) . ': ' . $function->getReturnType();
        $out["the signature of $name"] = rust_is(str_replace(['NULL', 'array (' . "\n" . ')'], ['null', '[]'], $got), $want);
    }
    return $out;
}

/**
 * Functions that a fiber waits for.
 *
 * @return array<string, ?string>
 */
function rust_waits(): array
{
    $out = [];
    $out['a wait'] = rust_is(wait(5), 'waited');
    $tasks = array_map(fn (int $ms) => async(fn (): string => wait($ms)), [15, 10, 5]);
    $out['waits side by side'] = rust_is(array_map(fn ($task) => await($task), $tasks), ['waited', 'waited', 'waited']);
    $seen = context();
    $out['the context of a call'] = rust_is($seen['done'], false);
    $out['its time left'] = $seen['deadline'] === ($seen['remaining_ms'] !== null) ? null : var_export($seen, true);
    return $out;
}

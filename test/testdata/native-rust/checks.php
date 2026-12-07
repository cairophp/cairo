<?php

// For test/native_rust_test.go: what must hold of native functions
// written in Rust wherever PHP code runs (a fiber, an isolated or a
// classic request, a script, an offload job, a world). The functions are
// those of test/testdata/rustfuncs: most are there as a quick function
// and, with "_later" behind the name, as one that waits.

declare(strict_types=1);

use Cairo\Native;
use Cairo\NativeException;

require_once __DIR__ . '/functions.php';

/**
 * Runs every check.
 *
 * @return array{checked: int, wrong: list<string>}
 */
function rust_checks(): array
{
    $checked = 0;
    $wrong = [];
    foreach (['', '_later'] as $how) {
        foreach ([...rust_values($how), ...rust_structs($how), ...rust_failures($how)] as $name => $problem) {
            $checked++;
            if ($problem !== null) {
                $wrong[] = "$name$how: $problem";
            }
        }
    }
    foreach ([...rust_numbers(), ...rust_functions(), ...rust_waits()] as $name => $problem) {
        $checked++;
        if ($problem !== null) {
            $wrong[] = "$name: $problem";
        }
    }
    return ['checked' => $checked, 'wrong' => $wrong];
}

/** Null when $got is $want, and what it is otherwise. */
function rust_is(mixed $got, mixed $want): ?string
{
    return $got === $want ? null : 'got ' . substr(var_export($got, true), 0, 300) . ', want ' . substr(var_export($want, true), 0, 300);
}

/** $value with the keys of its arrays in order: a map's keys are written sorted. */
function rust_sorted(mixed $value): mixed
{
    if (is_array($value)) {
        $value = array_map('rust_sorted', $value);
        ksort($value, SORT_STRING);
    }
    return $value;
}

/** The kind and the message that a call throws, or what it did instead. */
function rust_thrown(callable $function, mixed ...$args): string
{
    try {
        return 'returned ' . var_export($function(...$args), true);
    } catch (NativeException $e) {
        return $e->kind . ': ' . $e->getMessage();
    } catch (\Throwable $e) {
        return get_class($e) . ': ' . $e->getMessage();
    }
}

/** rust_thrown() of Native::call(). */
function rust_called(string $name, mixed ...$args): string
{
    return rust_thrown(fn () => Native::call($name, ...$args));
}

/**
 * Values that cross to Rust and back as they are: serde_json's Value
 * takes whatever PHP passes.
 *
 * @return array<string, ?string>
 */
function rust_values(string $how): array
{
    $out = [];
    $values = [
        'empty array' => [],
        'scalars' => ['i' => 1, 'min' => PHP_INT_MIN, 'max' => PHP_INT_MAX, 'f' => 1.5, 'whole' => 2.0,
            't' => true, 'f2' => false, 'n' => null, 's' => 'text', 'none' => '', 'unicode' => "\u{645}\u{635}\u{631} \u{1F600}"],
        'nested' => ['list' => [1, 'two', [3.0, [null]]], 'map' => ['a' => ['b' => ['c' => []]]]],
        'list' => [1, 2, 3],
        'integer keys' => [5 => 'five', 7 => 'seven'],
        'large' => ['s' => str_repeat('x', 100_000)],
    ];
    foreach ($values as $name => $value) {
        $got = Native::call("rprobe.same$how", $value);
        $want = $name === 'integer keys' ? ['5' => 'five', '7' => 'seven'] : $value;
        $out["same $name"] = rust_is(rust_sorted($got), rust_sorted($want));
    }
    // An object crosses as JSON text, which the crate reads for the type that is asked.
    $object = new class () implements JsonSerializable {
        public function jsonSerialize(): mixed
        {
            // Packing runs PHP code, which calls a native function again.
            return ['sum' => \Native\Rprobe\add(1, 2), 'list' => [1.5, null]];
        }
    };
    $out['an object'] = rust_is(Native::call("rprobe.same$how", ['o' => $object, 's' => (object) ['k' => 'v']]),
        ['o' => ['list' => [1.5, null], 'sum' => 3], 's' => ['k' => 'v']]);
    // A string of the type String is UTF-8: other bytes are refused, and not repeated.
    $got = rust_called("rprobe.same$how", ['s' => "\xff\xfe secret"]);
    $out['bytes that are no text'] = str_starts_with($got, 'arguments: wire: a string that is not UTF-8') && !str_contains($got, 'secret') ? null : $got;
    // 64 levels cross, and PHP packs no more.
    $deep = 'leaf';
    for ($i = 0; $i < 63; $i++) {
        $deep = [$deep];
    }
    $out['63 levels'] = rust_is(Native::call("rprobe.same$how", $deep), $deep);
    $got = rust_called("rprobe.same$how", [[$deep]]);
    $out['65 levels'] = str_starts_with($got, 'ValueError: ') ? null : $got;
    // An object says itself what it is in JSON, and that text can nest
    // deeper than anything else PHP packs: the crate reads 128 levels of
    // it and writes 64, and no more.
    $deep = fn (int $levels): JsonSerializable => new class ($levels) implements JsonSerializable {
        public function __construct(private int $levels)
        {
        }

        public function jsonSerialize(): mixed
        {
            return json_decode(str_repeat('[', $this->levels) . str_repeat(']', $this->levels), false, 1024);
        }
    };
    $out['JSON text of 60 levels'] = rust_is(json_encode(Native::call("rprobe.same$how", ['o' => $deep(60)])), '{"o":' . str_repeat('[', 60) . str_repeat(']', 60) . '}');
    $out['JSON text of 100 levels'] = rust_is(rust_called("rprobe.same$how", ['o' => $deep(100)]), 'internal: wire: nested deeper than 64 levels');
    $out['JSON text of 400 levels'] = rust_is(rust_called("rprobe.same$how", ['o' => $deep(400)]), 'arguments: wire: malformed JSON text');
    return $out;
}

/**
 * An array fills a struct by its fields' names, and the struct comes
 * back as an array.
 *
 * @return array<string, ?string>
 */
function rust_structs(string $how): array
{
    $out = [];
    $name = "rprobe.typed$how";
    $order = ['id' => 7, 'total' => 9.5, 'paid' => true, 'note' => "a\0b", 'status' => 'shipped', 'tags' => ['a', 'b'],
        'labels' => ['k' => 'v', 'a' => 'z'], 'lines' => [['sku' => 'x', 'qty' => 2]], 'coupon' => 'TEN'];
    $sorted = ['labels' => ['a' => 'z', 'k' => 'v']] + $order;
    $out['a struct'] = rust_is(Native::call($name, $order + ['unknown' => 'skipped', 'secret' => 'not read']), array_replace($order, $sorted));
    $function = 'Native\Rprobe\typed' . $how;
    $out['by position'] = rust_is($function(...array_values($order)), array_replace($order, $sorted));
    $out['by name'] = rust_is($function(...array_reverse($order)), array_replace($order, $sorted));
    $out['an Option left out'] = rust_is($function(...array_slice($order, 0, 8))['coupon'], null);
    $out['null for an Option'] = rust_is(Native::call($name, ['coupon' => null] + $order)['coupon'], null);
    $out['an integer for a float'] = rust_is(Native::call($name, ['total' => 9] + $order)['total'], 9.0);
    $out['a whole float for an integer'] = rust_is(Native::call($name, ['id' => 7.0] + $order)['id'], 7);
    $out['an object for a struct'] = rust_is(Native::call($name, ['lines' => [(object) ['sku' => 'o', 'qty' => 1]]] + $order)['lines'], [['sku' => 'o', 'qty' => 1]]);
    // What does not fit is refused, and the message repeats no value.
    $refused = [
        'a missing field' => [array_diff_key($order, ['total' => 1]), 'arguments: missing field `total`'],
        'null for what is no Option' => [['note' => null] + $order, null],
        'a string for an integer' => [['id' => 'secret-7'] + $order, null],
        'a float for an integer' => [['id' => 7.5] + $order, null],
        'a number too large for its type' => [['lines' => [['sku' => 'x', 'qty' => -1]]] + $order, null],
        'a variant that the enum has not' => [['status' => 'secret-state'] + $order, null],
        'a list for a struct' => [[1, 2, 3], null],
    ];
    foreach ($refused as $case => [$args, $want]) {
        $got = rust_called($name, $args);
        $out[$case] = match (true) {
            $want !== null => rust_is($got, $want),
            !str_starts_with($got, 'arguments: ') || str_contains($got, 'secret') => $got,
            default => null,
        };
    }
    return $out;
}

/**
 * Each way a call fails has its kind, and the next call works.
 *
 * @return array<string, ?string>
 */
function rust_failures(string $how): array
{
    $out = [];
    $name = "rprobe.fail$how";
    $out['a kind of its own'] = rust_is(rust_called($name, ['how' => 'kind']), 'not_found: no such order');
    $out['any other error'] = rust_is(rust_called($name, ['how' => 'plain']), 'error: invalid digit found in string');
    $out['a long message'] = rust_is(rust_called($name, ['how' => 'long']), 'error: ' . str_repeat('e', 5000));
    // A panic fails its own call: PHP is told which function, and no more.
    $out['a panic'] = rust_is(rust_called($name, ['how' => 'panic']), "internal: internal error in fn:$name");
    $out['after a panic'] = rust_is(rust_called($name, ['how' => 'fine']), "returned 'fine'");
    $out['a function of its own'] = rust_is(rust_thrown('Native\Rprobe\fail' . $how, 'kind'), 'not_found: no such order');
    $out['no such function'] = rust_is(rust_called('rprobe.nope'), 'unknown: this binary has no native function named rprobe.nope');
    $out['a large result'] = rust_is(strlen(Native::call("rprobe.big$how", ['bytes' => 300_000])), 300_000);
    return $out;
}

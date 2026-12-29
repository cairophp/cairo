<?php

// For test/native_test.go: what must hold of native functions wherever PHP
// code runs (a fiber, an isolated or a classic request, a script, an
// offload job, a world). The functions are those of test/probe: each is
// called as a quick function and, with "_later" behind its name, as one
// that waits.

declare(strict_types=1);

use Cairo\Native;
use Cairo\NativeException;

require_once __DIR__ . '/quick.php';
require_once __DIR__ . '/direct.php';
require_once __DIR__ . '/records.php';

/**
 * Runs every check.
 *
 * @return array{checked: int, wrong: list<string>}
 */
function native_checks(): array
{
    $checked = 0;
    $wrong = [];
    foreach (['', '_later'] as $how) {
        foreach ([...native_values($how), ...native_failures($how), ...native_vectors($how), ...native_records($how)] as $name => $problem) {
            $checked++;
            if ($problem !== null) {
                $wrong[] = "$name$how: $problem";
            }
        }
    }
    foreach ([...native_quick_way(), ...native_direct_way()] as $name => $problem) {
        $checked++;
        if ($problem !== null) {
            $wrong[] = "$name: $problem";
        }
    }
    return ['checked' => $checked, 'wrong' => $wrong];
}

/** $value with the keys of its arrays in order: Go writes a map's keys sorted. */
function native_sorted(mixed $value): mixed
{
    if (is_array($value)) {
        $value = array_map('native_sorted', $value);
        ksort($value, SORT_STRING);
    }
    return $value;
}

/**
 * Values that cross to Go and back as they are.
 *
 * @return array<string, ?string>
 */
function native_values(string $how): array
{
    $out = [];
    $values = [
        'empty array' => [],
        'scalars' => ['i' => 1, 'min' => PHP_INT_MIN, 'max' => PHP_INT_MAX, 'f' => 1.5, 'whole' => 2.0,
            't' => true, 'f2' => false, 'n' => null, 's' => 'text', 'none' => '', 'bytes' => "\0\xff\x80 no UTF-8"],
        'nested' => ['list' => [1, 'two', [3.0, [null]]], 'map' => ['a' => ['b' => ['c' => []]]]],
        'list' => [1, 2, 3],
        'large' => ['s' => str_repeat('x', 100_000)],
    ];
    foreach ($values as $name => $value) {
        $got = Native::call("probe.echo$how", $value);
        $out["echo $name"] = native_sorted($got) === native_sorted($value) ? null : 'came back as ' . substr(var_export($got, true), 0, 200);
    }
    $order = ['id' => 7, 'total' => 9.5, 'paid' => true, 'note' => "a\0b", 'blob' => "\xff\0", 'tags' => ['a', 'b'],
        'labels' => ['k' => 'v'], 'lines' => [['sku' => 'x', 'qty' => 2]], 'coupon' => 'TEN'];
    $got = Native::call("probe.typed$how", $order + ['unknown' => 'skipped']);
    $out['a struct'] = $got === $order ? null : 'came back as ' . var_export($got, true);
    $zero = ['id' => 0, 'total' => 0.0, 'paid' => false, 'note' => '', 'blob' => null, 'tags' => [],
        'labels' => [], 'lines' => [], 'coupon' => null];
    $got = Native::call("probe.typed$how");
    $out['a struct of nothing'] = $got === $zero ? null : 'came back as ' . var_export($got, true);
    $got = Native::call("probe.typed$how", ['total' => 9, 'extra' => 'kept']);
    $out['an integer for a float'] = $got['total'] === 9.0 && $got['extra'] === 'kept' ? null : var_export($got, true);
    return $out;
}

/** The kind and the message that a call throws, or what it did instead. */
function native_thrown(string $name, mixed ...$args): string
{
    try {
        return 'returned ' . var_export(Native::call($name, ...$args), true);
    } catch (NativeException $e) {
        return $e->kind . ': ' . $e->getMessage();
    } catch (Throwable $e) {
        return get_class($e) . ': ' . $e->getMessage();
    }
}

/**
 * Each way a call fails has its kind, and the next call works.
 *
 * @return array<string, ?string>
 */
function native_failures(string $how): array
{
    $out = [];
    $failures = [
        'kind' => 'not_found: no such order',
        'plain' => 'error: the database said no',
        'panic' => "internal: internal error in fn:probe.fail$how",   // what it panicked with is in the log only
        5 => 'arguments: wire: an integer does not fit a string',
        'fine' => "returned 'fine'",
    ];
    foreach ($failures as $way => $want) {
        $got = native_thrown("probe.fail$how", ['how' => $way]);
        $out["fail $way"] = $got === $want ? null : $got;
    }
    // Only what the binary registered has a name here: no operation of
    // Cairo's own, and no function by its operation.
    $unknown = ['dial', 'cache.purge', 'native.funcs', "fn:probe.echo$how", '', 'probe.nope', "probe.echo$how\0", 'Probe.Echo',
        "probe.echo$how ", str_repeat('a', 100_000)];
    foreach ($unknown as $i => $name) {
        $got = native_thrown($name, []);
        $out["unknown name $i"] = str_starts_with($got, 'unknown: ') && strlen($got) < 200 ? null : substr($got, 0, 200);
    }
    return $out;
}

/**
 * The decoder in C against internal/wire/testdata/vectors.txt, which
 * CAIRO_VECTORS names: probe.raw answers with a vector's bytes as they are.
 *
 * @return array<string, ?string>
 */
function native_vectors(string $how): array
{
    $out = [];
    foreach (file((string) getenv('CAIRO_VECTORS'), FILE_IGNORE_NEW_LINES) ?: [] as $line) {
        if ($line === '' || $line[0] === '#') {
            continue;
        }
        $fields = explode("\t", $line);
        if ($fields[1] === '-') {
            continue;   // no bytes: a result of none is written as null
        }
        if ($fields[0] === 'list nested 65 deep') {
            // C takes the levels of the event that a value comes in on top
            // of the format's 64, so a value alone is refused deeper.
            $fields[1] = str_repeat('0601000000', 16) . $fields[1];
        }
        $got = native_thrown("probe.raw$how", ['hex' => $fields[1]]);
        if (isset($fields[2])) {
            $want = 'returned ' . var_export(json_decode($fields[2], true, 512, JSON_THROW_ON_ERROR), true);
            $out["vector $fields[0]"] = $got === $want ? null : $got;
        } else {
            $out["malformed vector $fields[0]"] = str_starts_with($got, 'internal: ') ? null : $got;
        }
    }
    return $out === [] ? ['vectors' => 'CAIRO_VECTORS names no vectors'] : $out;
}

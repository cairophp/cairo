<?php

// For checks.php: the structs that a Go function returns, which cross as
// records (internal/wire/record.go). PHP has the arrays that it would have
// of maps: the same keys in the same order, and each its own to change.

declare(strict_types=1);

use Cairo\Native;

/** @return array<string, mixed> */
function native_record(int $i, int $text): array
{
    $odd = $i % 2 === 1;
    $dot = ['x' => -$i, 'y' => $i % 256];
    return [
        'id' => $i, 'price' => $i + 0.5, 'small' => 0.25, 'open' => $odd, 'text' => str_repeat('t', $text),
        'place' => ['name' => 'p'] + $dot, 'lines' => [['sku' => 'a', 'qty' => $i], ['sku' => 'b', 'qty' => 2]],
        'none' => [], 'next' => $odd ? ['sku' => 'n', 'qty' => $i] : null, 'any' => ['sku' => 'any', 'qty' => 1],
        'map' => ['k' => $dot], 'omits' => ['always' => 1] + ($odd ? ['seldom' => 's'] : []), 'digit' => [7 => '7'],
        'empty' => [], 'maybe' => $odd ? ['by' => $i] : [], 'at' => 'now',
    ];
}

/**
 * @return array<string, ?string>
 */
function native_records(string $how): array
{
    $out = [];
    // Around the room that a result has on the stack (16 KiB), and well past it.
    foreach ([[0, 0], [1, 0], [2, 5], [40, 0], [45, 1], [60, 3], [3, 9000], [1000, 10]] as [$rows, $text]) {
        $want = $rows === 0 ? [] : array_map(fn (int $i) => native_record($i, $text), range(0, $rows - 1));
        $got = Native::call("probe.records$how", ['rows' => $rows, 'text' => $text]);
        $out["$rows rows with $text bytes"] = $got === $want ? null : 'came back as ' . substr(var_export($got, true), 0, 2000);
    }
    $row = Native::call("probe.record$how", ['text' => 4]);
    $out['one struct'] = $row === native_record(0, 4) ? null : 'came back as ' . var_export($row, true);

    // A row is the caller's own: what is written to one is in no other, and
    // in no row of a later call.
    $line = fn (): array => Native::call("probe.record$how")['lines'];
    $lines = $line();
    $lines[0][] = 'pushed';
    $lines[0]['sku'] = 'changed';
    unset($lines[1]['sku']);
    $lines[1]['more'] = 1;
    $out['rows that are written to'] = $lines === [['sku' => 'changed', 'qty' => 0, 0 => 'pushed'], ['qty' => 2, 'more' => 1]]
        ? null : var_export($lines, true);
    $out['the rows after them'] = $line() === [['sku' => 'a', 'qty' => 0], ['sku' => 'b', 'qty' => 2]] ? null : var_export($line(), true);

    foreach ([0 => null, 64 => null, 65 => 'internal'] as $levels => $fails) {
        $got = native_thrown("probe.nested$how", ['levels' => $levels]);
        $want = $fails === null ? 'returned ' . var_export(native_nested($levels), true) : 'internal: ';
        $out["$levels structs, each in the one before"] = str_starts_with($got, $want) ? null : substr($got, 0, 200);
    }
    return $out;
}

/** @return ?array{inside: mixed} */
function native_nested(int $levels): ?array
{
    $top = null;
    while ($levels-- > 0) {
        $top = ['inside' => $top];
    }
    return $top;
}

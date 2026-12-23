<?php

// For test/jit_catch_test.go: locals that a catch reads after a function of
// PHP's own threw, in code that runs often enough for the JIT to compile it.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;

/** Counts until intdiv() throws, and says in the catch how far it came. */
function countedUntilItThrew(int $until): int
{
    for ($n = 0; ; $n++) {
        try {
            intdiv(1, $until - $n);
        } catch (DivisionByZeroError) {
            return $n;
        }
    }
}

/** @param list<int> $items */
function walk(array $items): void
{
    foreach ($items as $item) {
    }
}

function same(int $n): int
{
    return $n;
}

/**
 * The number of items, from the catch when intdiv() throws: null when the
 * catch found the local unset.
 *
 * @param list<int> $items
 */
function sizeInTheCatch(array $items, int $by): ?int
{
    walk($items);
    $n = count($items);
    try {
        intdiv(1, $by);
    } catch (DivisionByZeroError) {
        return $n ?? null;
    }
    return same($n);
}

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/caught', function (): Response {
    for ($i = 0; $i < 200; $i++) {
        sizeInTheCatch([1], 1);
    }
    $jit = function_exists('opcache_get_status') ? (opcache_get_status(false) ?: []) : [];
    return Response::json([
        'counted' => countedUntilItThrew(1000),
        'size' => sizeInTheCatch([1], 0),
        'jit' => (bool) ($jit['jit']['on'] ?? false),
        'kept' => function_exists('opcache_is_script_cached') && opcache_is_script_cached(__FILE__),
    ]);
});

return $app;

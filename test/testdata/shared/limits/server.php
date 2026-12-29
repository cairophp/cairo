<?php

// The limits of shared values as an app sets them: in the code, or in
// limits.yml when LIMITS_IN_FILE says so. For test/shared_limits_test.go.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;
use Cairo\Sync\Atomic;
use Cairo\Sync\Map;

require_once __DIR__ . '/version.php';

$app = new App();
$limits = require __DIR__ . '/limits.php';
if ($limits !== []) {
    $app->sharedLimits(...$limits);
}
$app->threads(2);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

/** The class of what $try throws, or 'allowed'. */
function refusal(callable $try): string
{
    try {
        $try();
        return 'allowed';
    } catch (Exception $e) {
        return $e::class;
    }
}

// What each limit lets through and what it refuses.
$http->get('/probe', static function (): Response {
    $fill = Map::named('fill');
    $fill->clear();
    $stored = 0;
    $full = refusal(static function () use ($fill, &$stored): void {
        for (; $stored < 5000; $stored++) {
            $fill->store("k$stored", str_repeat('x', 1000));
        }
    });
    $fill->clear();
    return Response::json([
        'names' => [refusal(static fn () => Atomic::named('a')), refusal(static fn () => Atomic::named('b')), refusal(static fn () => Atomic::named('c'))],
        'value' => [refusal(static fn () => $fill->store('small', str_repeat('x', 1500))), refusal(static fn () => $fill->store('large', str_repeat('x', 4096)))],
        'full' => $full,
        'stored' => $stored,
    ]);
});

// A value and a count that the code of one version leaves for the next.
$http->get('/keep', static function (): Response {
    Map::named('kept')->store('by', version());
    return Response::text((string) Atomic::named('a')->add(1));
});
$http->get('/kept', static fn (): Response => Response::text(version() . ' reads ' . Map::named('kept')->load('by', 'nothing') . ', ' . Atomic::named('a')->load()));

return $app;

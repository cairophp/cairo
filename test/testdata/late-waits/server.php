<?php

// For test/late_waits_test.go: the waits of waits.php in requests, and
// requests that each wait once.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\sleep;

require __DIR__ . '/waits.php';

$app = new App();
$http = $app->http((string) getenv('CAIRO_HTTP'));

$http->get('/late', static fn (Request $req): Response => Response::text(late((string) $req->query('in'))));

$http->get('/mixed', static fn (): Response => Response::text(implode(', ', mixed(2000)) ?: 'as it should be'));

// A request that sleeps ?ms under a deadline of its own.
$http->get('/nap', static function (Request $req): Response {
    Context::current()->withTimeout(30.0)->run(static fn () => sleep((int) $req->query('ms') / 1000));
    return Response::text('slept');
});

// How many fibers of the thread are parked, the one that asks not among them.
$http->get('/parked', static fn (): Response => Response::text((string) \cairo_parked()));

return $app;

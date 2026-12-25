<?php

// For test/sleep_hooks_test.go: PHP's own sleeps with a time that is no
// integer. This file declares no strict types, so PHP converts a float, a
// numeric string and null as it does in most code of an app; strict.php is
// the same call from a file that declares them. CAIRO_CONCURRENCY=classic
// serves each request on its thread's own stack, CAIRO_TIMEOUT gives the
// requests a deadline.

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Middleware;

$app = new App();
if (getenv('CAIRO_CONCURRENCY') === 'classic') {
    $app->concurrency('classic');
}
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
if (($timeout = (float) getenv('CAIRO_TIMEOUT')) > 0) {
    $http->use(Middleware::timeout($timeout));
}

$http->get('/ok', static fn (): Response => Response::text("ok\n"));

// A sleep of 0.4 s (of 1 s for sleep(), and of 3 s for ?as=long).
$http->get('/wait', static function (Request $req): Response {
    match ($req->query('as')) {
        'float' => usleep(400000.0),
        'string' => usleep('400000'),
        'nanosleep' => time_nanosleep(0.0, '400000000'),
        'sleep' => sleep(1.0),
        'long' => sleep('3'),
        default => usleep(400000),
    };
    return Response::text("ok\n");
});

// What PHP says as it converts the time, as the app's error handler hears it.
$http->get('/notices', static function (Request $req): Response {
    $heard = [];
    set_error_handler(static function (int $level, string $message) use (&$heard): bool {
        $heard[] = $message;
        return true;
    });
    try {
        match ($req->query('as')) {
            'fraction' => usleep(1000.5),
            'null' => usleep(null),
            'float-string' => time_nanosleep('0.5', 1000000),
            default => usleep(1000),
        };
    } finally {
        restore_error_handler();
    }
    return Response::json($heard);
});

// A variable that was a sleep's time is its caller's, as it was.
$http->get('/kept', static function (Request $req): Response {
    $time = $req->query('for');
    usleep($time);
    return Response::text(gettype($time) . " $time\n");
});

$http->get('/strict', static fn (): Response => Response::text((require __DIR__ . '/strict.php')() . "\n"));

return $app;

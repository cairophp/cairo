<?php

// For test/bodies_fuzz_test.go: large bodies in both directions, on threads
// that are replaced, that reload and that die, with little memory.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\sleep;

$app = (new App())
    ->threads(3)
    ->concurrency((string) (getenv('CAIRO_MODE') ?: 'fibers'))
    ->maxRequests(150);
$http = $app->http((string) getenv('CAIRO_HTTP'));
$http->use(Cairo\Middleware::timeout(1.0));

$http->post('/echo', static fn (Request $req): Response => Response::text($req->body()));

// Reads the body after other requests ran.
$http->post('/later', static function (Request $req): Response {
    sleep(0.01);

    return Response::text(md5($req->body()));
});

// The same string is two answers' at once, and PHP's to keep.
$http->get('/kept', static function (Request $req): Response {
    static $kept = [];
    $n = (int) $req->query('n');
    $kept[$n] ??= str_repeat(chr(97 + $n % 26), $n);

    return Response::text($kept[$n]);
});

$http->get('/new', static function (Request $req): Response {
    $n = (int) $req->query('n');

    return Response::text(str_repeat(chr(97 + $n % 26), $n));
});

// Answers after its deadline.
$http->get('/late', static function (): Response {
    try {
        sleep(30);
    } catch (\Throwable) {
    }

    return Response::text(str_repeat('l', 1 << 20));
});

// Holds its thread past the deadline of what waits there, bodies and all.
$http->get('/busy', static function (): Response {
    $until = hrtime(true) + 1_200_000_000;
    while (hrtime(true) < $until) {
        hash_pbkdf2('sha256', 'a', 'b', 200_000);
    }

    return Response::text('');
});

// Ends the thread with a fatal error, whatever else it holds.
$http->get('/fatal', static fn (): Response => Response::text((string) require __DIR__ . '/fatal.php'));

$http->get('/ok', static fn (): Response => Response::text('ok'));

return $app;

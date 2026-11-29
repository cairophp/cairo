<?php

// A class of the app that extends a class of a listed extension. PHP gave
// Lines its own copy of fgets() when it linked the class, which is before
// the app's list marks SplFileObject::fgets(): on this run as this file is
// compiled, and with opcache from the first thread that ever loaded it.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

final class Lines extends SplFileObject
{
}

$app = new App();
$app->nonBlocking(['spl:SplFileObject::fgets'], concurrent: getenv('CAIRO_NB_LEVEL') === 'concurrent');
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ping', fn (): Response => Response::text('pong'));

// Reads a line from the pipe ?fifo=, which has none yet.
$http->get('/line', function (Request $req): Response {
    $start = hrtime(true);
    $line = (new Lines((string) $req->query('fifo'), 'r+'))->fgets();
    return Response::json(['line' => trim($line), 'waited' => (hrtime(true) - $start) / 1e9]);
});

return $app;

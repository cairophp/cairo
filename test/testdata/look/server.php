<?php

// For test/look_test.go: answers that say which request they are of, short
// ones and ones that Go is lent, from threads that are replaced as they
// serve.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = (new App())
    ->threads((int) (getenv('CAIRO_LOOK_THREADS') ?: 2))
    ->concurrency((string) (getenv('CAIRO_MODE') ?: 'fibers'))
    ->maxRequests(60);
$http = $app->http((string) getenv('CAIRO_HTTP'));

// The request's number, and ?pad bytes behind it.
$http->get('/n', static function (Request $req): Response {
    $n = (string) $req->query('n');

    return Response::text($n . ':' . str_repeat('.', (int) $req->query('pad')));
});

return $app;

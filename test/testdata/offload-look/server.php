<?php

// For test/offload_look_test.go: a request that sends offload() jobs one
// after the other, short ones or ones that compute for a while, and says
// what its thread's looks for their results came to. probe.looks is the
// tests' binary's count of them (test/probe/look.go).

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Native;

use function Cairo\offload;

/** Computes for $us microseconds and says what it was given. */
function spin(int $n, int $us): int
{
    $until = hrtime(true) + $us * 1000;
    while (hrtime(true) < $until) {
    }
    return $n;
}

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: '127.0.0.1:8080');

$http->get('/jobs', function (Request $req): Response {
    $n = (int) $req->query('n');
    $us = (int) $req->query('us');
    $before = Native::call('probe.looks');
    $sum = 0;
    for ($i = 1; $i <= $n; $i++) {
        $sum += offload('spin', $i, $us);
    }
    $after = Native::call('probe.looks');
    return Response::json([
        'sum' => $sum,
        'left_out' => $after['left_out'] - $before['left_out'],
        'missed' => $after['missed'] - $before['missed'],
        'caught' => $after['caught'] - $before['caught'],
    ]);
});

return $app;

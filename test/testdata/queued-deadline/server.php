<?php

// One thread that computes for most of the time a request has, for
// test/queued_deadline_test.go: a request behind it is past its deadline
// at about the moment the thread comes to it.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;
use Cairo\Middleware;

$app = (new App())->threads(1)->timeSlice(0);
$http = $app->http((string) getenv('CAIRO_HTTP'))->use(Middleware::timeout(0.1));
$http->get('/spin', function (): Response {
    $end = hrtime(true) + 90_000_000;
    while (hrtime(true) < $end) {
        md5('x');
    }
    return Response::text('spun');
});
$http->get('/fast', fn (): Response => Response::text('fast'));

return $app;

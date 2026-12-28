<?php

// Two HTTP servers of one app, for test/stop_test.go.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\{Request, Response};

$app = new App();
foreach (['CAIRO_HTTP', 'CAIRO_HTTP2'] as $name) {
    $http = $app->http((string) getenv($name));
    $http->get('/', fn (): Response => Response::text('up'));
    $http->get('/slow', function (Request $req): Response {
        Cairo\sleep((float) $req->query('seconds'));
        return Response::text('slept');
    });
}
return $app;

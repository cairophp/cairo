<?php

// An extension that writes its table of handlers for every object, on two
// PHP threads: the class is that of handlers.c beside this file.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = new App();
$app->threads(2);
$app->nonBlocking(['handlers']);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ping', fn (): Response => Response::text('pong'));

// Makes ?n= objects, each gone before the next.
$http->get('/churn', function (Request $req): Response {
    for ($i = (int) $req->query('n'); $i > 0; $i--) {
        new HandlersRewritten();
    }
    return Response::json(handlers_counts());
});

$http->get('/counts', fn (): Response => Response::json(handlers_counts()));

return $app;

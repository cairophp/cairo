<?php

// An extension that writes its table of handlers for every object, on two
// PHP threads: the class is that of handlers.c beside this file.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

final class HandlersPair extends HandlersRewritten
{
}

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

// The same of a class that extends the extension's, each with an object of
// the extension's class that its create_object makes beside it.
$http->get('/pairs', function (Request $req): Response {
    for ($i = (int) $req->query('n'); $i > 0; $i--) {
        new HandlersPair();
    }
    return Response::json(handlers_counts());
});

// An object of the class whose first object is a fatal error.
$http->get('/failing', function (): Response {
    new HandlersFailing();
    return Response::text('made');
});

$http->get('/counts', fn (): Response => Response::json(handlers_counts()));

return $app;

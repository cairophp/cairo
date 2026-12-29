<?php

// Handlers of isolated mode whose answer begins before they return.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;

$app = new App();
$app->threads(1)->concurrency('isolated');
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->get('/lost', function (): Response {
    echo 'begun';
    flush();
    return Response::json(['never' => 'sent'], 201);
});
$http->get('/empty', function (): Response {
    echo 'all';
    flush();
    return new Response();
});
$http->get('/nothing', function (): void {
    echo 'all';
    flush();
});

return $app;

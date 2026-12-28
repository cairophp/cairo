<?php

// One request at a time on one PHP thread, with the numbers beside it.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;

$app = new App();
$app->threads(1)->concurrency('isolated');
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->metrics();
$http->get('/wait', function (): Response {
    usleep(1_500_000);
    return Response::text('waited');
});

return $app;

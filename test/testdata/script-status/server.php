<?php

// A classic app that is more than its scripts: with a route of its own,
// Cairo's PHP runs around each script and answers for it.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;

$app = new App();
$app->concurrency('classic');
$http = $app->http(getenv('CAIRO_HTTP') ?: '127.0.0.1:8080');
$http->get('/ping', fn (): Response => Response::text('pong'));
$http->scripts(__DIR__ . '/../../../examples/classic/site');

return $app;

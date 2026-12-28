<?php

// The page of site/ where Cairo reads the request: in isolated mode, where
// a handler includes it, or as a script of a classic app that has a route
// of its own too (so PHP does not read its requests).

use Cairo\App;
use Cairo\Http\Response;

$mode = (string) getenv('AS_PHP_MODE');
$app = (new App())->concurrency($mode);
$http = $app->http((string) getenv('CAIRO_HTTP'));
$http->get('/route', static fn (): Response => Response::text('a route'));
if ($mode === 'classic') {
    $http->scripts(__DIR__ . '/site');
} else {
    $http->fallback(static function (): void {
        require __DIR__ . '/site/request.php';
    });
}

return $app;

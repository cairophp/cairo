<?php

// The declared apps of test/thread_start_test.go.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;

$app = (new App())->threads(1)->concurrency((string) getenv('CAIRO_CONCURRENCY'));
$http = $app->http((string) getenv('CAIRO_HTTP'));
if ($app->classic()) {
    $http->scripts(__DIR__ . '/site');
}
if (getenv('CAIRO_TEST_ROUTES') !== false) {
    $greeting = $_SERVER['CAIRO_TEST_GREETING'] ?? 'nobody';   // the environment, as the thread's declaration has it
    $finds = require __DIR__ . '/finds.php';
    $http->get('/finds', static fn (): Response => Response::json(['greeting' => $greeting] + $finds()));
    $http->get('/settle', static function (): Response {
        require __DIR__ . '/settle.php';
        return Response::text('called');
    });
}

return $app;

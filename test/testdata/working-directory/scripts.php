<?php

// For test/working_directory_test.go: a declared app whose every route is
// scripts(), which Cairo serves as PHP's own requests, with no PHP of the
// app around a script.

declare(strict_types=1);

use Cairo\App;

$app = (new App())->concurrency('classic');
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->scripts(__DIR__ . '/site');

return $app;

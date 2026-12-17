<?php

// The routes of the app in cairo.yml. The App starts from the file: its
// threads, its limits and its HTTP server, which http() returns with no
// address to add the routes to.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = new App();

$app->http()->get('/settings', fn (Request $req): Response => Response::json([
    'memory_limit' => ini_get('memory_limit'),
    'precision' => ini_get('precision'),
    'timezone' => date_default_timezone_get(),
    'php_ini' => basename((string) php_ini_loaded_file()),
    'threads_set_in_file' => $app->configured('threads'),
    'http_in_file' => $app->configured('http'),
    'grpc_in_file' => $app->configured('grpc'),
]));

return $app;

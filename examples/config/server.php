<?php

// The routes of the app in cairo.yml. The process starts from the file: its
// threads, its limits and its HTTP server, which a Server with no address
// is, to add the routes to.

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

$inFile = [
    'threads_set_in_file' => Config::configured('threads'),
    'http_in_file' => Config::configured('http'),
    'grpc_in_file' => Config::configured('grpc'),
];

$http = new Server();
$http->get('/settings', fn (Request $req): Response => Response::json([
    'memory_limit' => ini_get('memory_limit'),
    'precision' => ini_get('precision'),
    'timezone' => date_default_timezone_get(),
    'php_ini' => basename((string) php_ini_loaded_file()),
] + $inFile));

$http->serve();

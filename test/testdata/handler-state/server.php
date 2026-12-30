<?php

declare(strict_types=1);

// Handlers that change what PHP keeps for a request, or read what it has of
// one: nothing of it is the next request's.

use Cairo\Config;
use Cairo\Http\Response;
use Cairo\Http\Server;

Config::concurrency(getenv('CAIRO_CONCURRENCY') ?: 'fibers');
$_SERVER['APP_SETTING'] = 'kept';   // as Dotenv puts an app's settings there
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

// A callback for the answer's headers. Request 3 sets none.
$http->get('/callback', function () {
    $n = $_GET['n'];
    if ($n !== '3') {
        header_register_callback(fn () => header("X-Late: $n"));
    }
    header('X-Early: yes');
    usleep(2000);
    echo 'called';
});

// Which of the command line's keys a request has.
$http->get('/server', fn () => Response::json([
    'argv' => $_SERVER['argv'] ?? null,
    'argc' => $_SERVER['argc'] ?? null,
    'self' => $_SERVER['PHP_SELF'] ?? null,
    'file' => $_SERVER['SCRIPT_FILENAME'] ?? null,
    'setting' => $_SERVER['APP_SETTING'] ?? null,
    'method' => $_SERVER['REQUEST_METHOD'] ?? null,
    'time' => abs(microtime(true) - $_SERVER['REQUEST_TIME_FLOAT']) < 1.0,
]));

$http->serve();

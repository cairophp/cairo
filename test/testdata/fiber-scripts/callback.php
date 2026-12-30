<?php

declare(strict_types=1);

// A handler whose PHP code has a callback for the answer's headers.

use Cairo\Config;
use Cairo\Http\Server;

Config::concurrency(getenv('CAIRO_CONCURRENCY') ?: 'fibers');
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');
$http->get('/', function () {
    $n = $_GET['n'];
    if ($n !== '3') {
        header_register_callback(fn () => header("X-Late: $n"));
    }
    header('X-Early: yes');
    usleep(2000);
    echo 'called';
});
$http->serve();

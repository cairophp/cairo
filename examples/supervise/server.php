<?php

// Thread supervision: a PHP thread that dies (here, a fatal error: a file
// that declares a function is included twice) is replaced, and the requests
// it held get 500 instead of hanging. An offload thread that dies is replaced too, and the fiber that
// waits for the job it ran gets an OffloadException. Config::maxRequests()
// and Config::maxMemory() replace a thread with a fresh one before leaks
// pile up, without failing any request, and the old one serves until the
// new one is there. Config::maxInFlight() caps requests per thread; the rest
// wait in Go. This file runs once: a new thread gets its copy of the
// handlers from the program, whose own thread serves nobody.
//
//     cairo run --threads 2 examples/supervise/server.php
//     curl localhost:8080/boot; curl localhost:8080/crash; curl localhost:8080/boot

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Server;

if (in_array(getenv('CAIRO_CONCURRENCY'), ['isolated', 'classic'], true)) {
    Config::concurrency(getenv('CAIRO_CONCURRENCY'));
}
Config::maxRequests((int) (getenv('CAIRO_MAX_REQUESTS') ?: 0));
Config::maxMemory(getenv('CAIRO_MAX_MEMORY') ?: 0);
Config::maxInFlight(requests: (int) (getenv('CAIRO_MAX_IN_FLIGHT') ?: 0));
Config::maxRunning(threads: (int) (getenv('CAIRO_MAX_RUNNING') ?: 0));

$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

require __DIR__ . '/routes.php';

$http->serve();

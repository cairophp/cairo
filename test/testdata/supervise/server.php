<?php

// The routes of examples/supervise on an App, which every PHP thread builds
// by running this file: for the tests of one thread that dies or is replaced
// (a program's requests share its own thread with --threads 1), and of a
// boot that takes time (CAIRO_BOOT_MS) or is counted (CAIRO_BOOT_LOG).

declare(strict_types=1);

use Cairo\App;

usleep((int) getenv('CAIRO_BOOT_MS') * 1000);
// A line for each run of this file: an offload thread runs it at its first
// job unless the server was told how many to start.
if (($log = getenv('CAIRO_BOOT_LOG')) !== false) {
    file_put_contents($log, "booted\n", FILE_APPEND | LOCK_EX);
}

$app = new App();
if (in_array(getenv('CAIRO_CONCURRENCY'), ['isolated', 'classic'], true)) {
    $app->concurrency(getenv('CAIRO_CONCURRENCY'));
}
$app->maxRequests((int) (getenv('CAIRO_MAX_REQUESTS') ?: 0))
    ->maxMemory(getenv('CAIRO_MAX_MEMORY') ?: 0)
    ->maxInFlight(requests: (int) (getenv('CAIRO_MAX_IN_FLIGHT') ?: 0))
    ->maxRunning(threads: (int) (getenv('CAIRO_MAX_RUNNING') ?: 0));

$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
require __DIR__ . '/../../../examples/supervise/routes.php';

return $app;

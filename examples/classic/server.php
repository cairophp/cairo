<?php

// Classic PHP: a PHP request of its own for every HTTP request, as under
// PHP-FPM, for apps that are a set of scripts (WordPress, Drupal, a folder
// of .php files). scripts() maps each request to a script under site/, as
// nginx's try_files does in front of PHP-FPM, and Go serves the other files.

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Server;
use Cairo\Middleware;

Config::concurrency(getenv('CAIRO_CONCURRENCY') ?: 'classic');
Config::threads((int) (getenv('CAIRO_THREADS') ?: 4));

$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');
if (($timeout = (float) getenv('CAIRO_TIMEOUT')) > 0) {
    $http->use(Middleware::timeout($timeout));
}
$http->scripts(__DIR__ . '/site');

$http->serve();

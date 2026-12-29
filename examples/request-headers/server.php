<?php

// What PHP gets of a request's headers, cookies and input. Go hands on the headers
// whose names are letters, digits and "-" (so that X_Forwarded_For cannot
// stand in for X-Forwarded-For in $_SERVER), and neither Proxy nor a Host
// field. Cookies are read by PHP's own rules, in every mode.

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

Config::concurrency(getenv('CAIRO_CONCURRENCY') ?: 'isolated');
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

if (getenv('STRICT_ERRORS')) {
    // As Laravel does: every warning is an exception.
    set_error_handler(static fn (int $no, string $message) => throw new ErrorException($message, 0, $no));
}

$http->get('/seen', static function (Request $req): Response {
    static $served = 0;
    return Response::json([
        'served' => ++$served,   // by this thread
        'forwarded' => $req->header('X-Forwarded-For'),
        'underscore' => $req->header('X_Forwarded_For'),
        'proxy' => $req->header('Proxy'),
        'env_proxy' => getenv('HTTP_PROXY'),
        // Isolated mode's superglobals.
        'server' => array_filter($_SERVER, static fn ($key) => str_starts_with((string) $key, 'HTTP_'), ARRAY_FILTER_USE_KEY),
        'cookies' => $_COOKIE,
        'query' => count($_GET),
    ]);
});

// filter_input() reads the request's input in isolated and classic mode.
$http->route('*', '/filter', static function (): void {
    require __DIR__ . '/../classic/site/filter.php';
});

$http->serve();

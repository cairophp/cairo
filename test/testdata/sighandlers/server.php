<?php

// For test/sighandlers_test.go: a server whose PHP starts a request again
// while it serves. A thread that exit() ends is replaced by one that starts
// its own, and in classic mode (CAIRO_CONCURRENCY) every request is a PHP
// request. /handlers says which signals have a handler that asks for no
// signal stack (probe.handlers_off_stack, in the tests' binary only).

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;
use Cairo\Native;

$app = new App();
if (getenv('CAIRO_CONCURRENCY') === 'classic') {
    $app->concurrency('classic');
}
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ok', static fn (): Response => Response::text("ok\n"));

$http->get('/exit', static function (): never {
    exit();
});

$http->get('/handlers', static fn (): Response => Response::json(Native::call('probe.handlers_off_stack')));

return $app;

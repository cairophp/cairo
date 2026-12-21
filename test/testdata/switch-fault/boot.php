<?php

// For test/switch_fault_test.go: the fatal error at a fiber switch comes while
// server.php runs, before any request (probe.fail_switch, in the tests'
// binary only): a Fiber of server.php's own arms it and ends.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;
use Cairo\Native;
use Cairo\RequestLocal;

final class Seen
{
    public static int $requests = 0;
}

// A request-local static: what moves at each fiber switch.
RequestLocal::register(Seen::class, 'requests');

$fiber = new Fiber(static function (): void {
    Native::call('probe.fail_switch');
});
$fiber->start();

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->get('/ok', fn (): Response => Response::text("ok\n"));
return $app;

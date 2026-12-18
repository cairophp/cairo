<?php

// For test/switch_fault_test.go: a fiber arms a fatal error for the next
// fiber switch of its thread (probe.fail_switch, in the tests' binary only)
// and ends, so the error comes on the switch out of a fiber that has ended.
// A Fiber of the app's own: a task's fiber waits for its next task instead.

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

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->get('/fail', function (): Response {
    $fiber = new Fiber(static function (): void {
        Native::call('probe.fail_switch');
    });
    $fiber->start();
    return Response::text("after\n");
});
$http->get('/ok', fn (): Response => Response::text("ok\n"));
return $app;

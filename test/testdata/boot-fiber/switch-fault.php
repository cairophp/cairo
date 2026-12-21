<?php

// For test/boot_fiber_test.go: a fatal error at the fiber switch as a Fiber
// of server.php ends (probe.fail_switch, in the tests' binary only), where a
// request-local static moves.

declare(strict_types=1);

final class Seen
{
    public static int $requests = 0;
}

Cairo\RequestLocal::register(Seen::class, 'requests');
Cairo\Native::call('probe.fail_switch');
$fiber = new Fiber(static function (): void {
});
$fiber->start();

$app = new Cairo\App();
$app->http(getenv('CAIRO_HTTP') ?: ':8080');
return $app;

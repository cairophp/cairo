<?php

// For test/boot_fiber_test.go: a Fiber that server.php starts calls a native
// function (probe.echo, in the tests' binary only) and logs its answer.

declare(strict_types=1);

use Cairo\Http\Response;

$fiber = new Fiber(static function (): void {
    error_log('from a fiber of server.php: ' . json_encode(Cairo\Native::call('probe.echo', ['said' => 'hello'])));
});
$fiber->start();

$app = new Cairo\App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->get('/ok', fn (): Response => Response::text("ok\n"));
return $app;

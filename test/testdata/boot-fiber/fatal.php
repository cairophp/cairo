<?php

// For test/boot_fiber_test.go: a Fiber that server.php starts while it runs
// passes memory_limit.

declare(strict_types=1);

$fiber = new Fiber(static function (): void {
    ini_set('memory_limit', '16M');
    $a = [];
    while (true) {
        $a[] = str_repeat('x', 1 << 20);
    }
});
$fiber->start();

$app = new Cairo\App();
$app->http(getenv('CAIRO_HTTP') ?: ':8080');
return $app;

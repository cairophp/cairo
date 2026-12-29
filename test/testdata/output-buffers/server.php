<?php

// Handlers that leave output buffers open in ways ob_end_flush() does not
// end, for test/output_buffers_test.go. CAIRO_MODE=isolated or classic.

declare(strict_types=1);

use Cairo\App;

$app = (new App())->concurrency((string) (getenv('CAIRO_MODE') ?: 'isolated'));
$http = $app->http((string) getenv('CAIRO_HTTP'));
$upper = static fn (string $page): string => strtoupper($page);

// What ob_start()'s third argument leaves out, PHP refuses until the request ends.
$http->get('/fixed', function (): void {
    echo 'below ';
    ob_start(null, 0, 0);
    echo 'inside';
});
$http->get('/fixed/callback', function () use ($upper): void {
    ob_start($upper, 0, PHP_OUTPUT_HANDLER_CLEANABLE);
    echo 'inside';
});
$http->get('/fixed/finish', function (): void {
    ob_start(null, 0, 0);
    echo 'inside';
    fastcgi_finish_request();
    ob_start(null, 0, 0);
    echo 'nobody reads this';
});

// The app closed every buffer, Cairo's too, and opened its own in its place.
$http->get('/own', function () use ($upper): void {
    echo 'dropped';
    while (ob_get_level() > 0) {
        ob_end_clean();
    }
    ob_start($upper);
    echo 'page';
});

// Its text must not be there for the request after it.
$http->get('/throws', function (): void {
    echo 'below ';
    ob_start(static fn (string $page): string => throw new RuntimeException('no page'));
    echo 'inside';
});
$http->get('/all', function (): void {
    echo 'all at level ', ob_get_level();
    while (ob_get_level() > 0) {
        ob_end_flush();
    }
});

return $app;

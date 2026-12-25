<?php

// The declared app of test/disable_functions_test.go.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;

$app = new App();
if (($mode = (string) getenv('CAIRO_CONCURRENCY')) !== '') {
    $app->concurrency($mode);
}
$app->http((string) getenv('CAIRO_HTTP'))
    ->get('/disabled', static fn (): Response => Response::json((require __DIR__ . '/disabled.php')()));

return $app;

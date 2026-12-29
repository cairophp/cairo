<?php

// The page of site/ as a handler (KIND=isolated, KIND=classic) or as a
// script of a declared app (KIND=scripts).

declare(strict_types=1);

use Cairo\App;
use Cairo\Middleware;

require_once __DIR__ . '/store.php';

$kind = getenv('KIND') ?: 'isolated';
$app = (new App())->concurrency($kind === 'isolated' ? 'isolated' : 'classic');
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->use(Middleware::timeout(1));
if ($kind === 'scripts') {
    $http->scripts(__DIR__ . '/site');
} else {
    session_set_save_handler(new WaitingStore(), false);
    $http->get('/visits.php', visits(...));
}

return $app;

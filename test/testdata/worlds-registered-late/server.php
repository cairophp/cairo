<?php

// A static is registered as request-local after the first World was made:
// it has a value per world by then, and the server must not start.

declare(strict_types=1);

use Cairo\App;
use Cairo\RequestLocal;
use Cairo\World;

final class Tenant
{
    public static string $current = 'none';
}

$world = new World();
RequestLocal::register(Tenant::class, 'current');

$app = new App();
$app->http(getenv('CAIRO_HTTP') ?: ':8080');

return $app;

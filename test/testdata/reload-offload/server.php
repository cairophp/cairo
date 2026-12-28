<?php

// An offload job that ends its thread with a fatal error, some time after it
// has begun.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;
use Cairo\OffloadException;
use Cairo\Sync\Atomic;

use function Cairo\offload;

function doomed(): int
{
    Atomic::named('begun')->add(1);
    usleep(500_000);
    ini_set('memory_limit', '8M');
    return strlen(str_repeat('x', 50 << 20));
}

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->get('/doomed', function (): Response {
    try {
        return Response::text((string) offload('doomed'));
    } catch (OffloadException) {
        return Response::text('the thread died');
    }
});
$http->get('/begun', fn (): Response => Response::text((string) Atomic::named('begun')->load()));
$http->get('/job', fn (): Response => Response::text(offload('strrev', 'done')));

return $app;

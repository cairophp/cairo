<?php

declare(strict_types=1);

// Tasks that go on after the request that started them was answered.

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\go;

$app = (new App())
    ->threads(1)
    ->concurrency((string) getenv('LATE_MODE'))
    ->maxRequests((int) getenv('LATE_MAX_REQUESTS'));
$http = $app->http((string) getenv('CAIRO_HTTP'));
$http->get('/', fn () => Response::text('up'));
$http->get('/task/{wait}', function (Request $r, Context $ctx): Response {
    $wait = match ($r->param('wait')) {
        'sleep' => fn () => Cairo\sleep(0.6),
        'steps' => function (): void {
            for ($i = 0; $i < 6; $i++) {
                Cairo\sleep(0.1);
            }
        },
        'pipe' => fn () => fread(popen('sleep 0.6; echo done', 'r'), 16),
        'long' => fn () => Cairo\sleep(30.0),
    };
    go(function () use ($ctx, $wait): void {
        error_log('the task began');
        $ctx->withoutCancel(60)->run($wait);
        error_log('all of it ran');
    });
    return Response::text('answered');
});
// Of no request, and with no end: nobody waits for it.
$http->get('/endless', function (): Response {
    go(fn () => Context::background()->run(function (): void {
        error_log('the task began');
        while (true) {
            Cairo\sleep(0.05);
        }
    }));
    return Response::text('answered');
});

return $app;

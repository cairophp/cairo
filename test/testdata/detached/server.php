<?php

// Work that goes on after its request was answered waits for a message of a
// named channel, and a fatal error of another request ends its PHP thread.

declare(strict_types=1);

use Cairo\{App, Channel, Context};
use Cairo\Http\{Request, Response};
use Cairo\Sync\Atomic;

$app = new App();
$app->threads(1);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$jobs = Channel::named('jobs', 100);
$seen = Atomic::named('seen');
$thread = bin2hex(random_bytes(8));

$http->get('/thread', fn (): Response => Response::text($thread));
$http->get('/consume', function () use ($jobs, $seen): Response {
    Context::defer(static function () use ($jobs, $seen): void {
        foreach ($jobs as $_) {
            $seen->add(1);
        }
    });
    return Response::text('consuming');
});
$http->get('/seen', fn (): Response => Response::text((string) $seen->load()));
$http->get('/send', function (Request $req) use ($jobs): Response {
    $jobs->send($req->query('job'));
    return Response::text('sent');
});
$http->get('/take', function (Request $req, Context $ctx) use ($jobs): Response {
    return Response::text((string) $ctx->withTimeout(3)->run(static fn (): mixed => $jobs->recv()));
});
$http->get('/fatal', function (): Response {
    ini_set('memory_limit', '8M');
    return Response::text((string) strlen(str_repeat('x', 50 << 20)));
});

return $app;

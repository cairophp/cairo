<?php

declare(strict_types=1);

// An answer from Go that the PHP thread has no room for
// (test/fatal_answer_test.go).

use Cairo\App;
use Cairo\Http\{Response, WebSocket};
use Cairo\Native;
use Cairo\Sync\Map;

$app = new App();
$app->threads(1);
$http = $app->http((string) getenv('CAIRO_HTTP'));

$http->get('/fill', function (): Response {
    $map = Map::named('large');
    for ($i = 0; $i < 60; $i++) {
        $map->store($i, str_repeat('x', 1_000_000));
    }
    return Response::text((string) $map->count());
});

// Its answer is 60 MB, past the hard limit of 32 MiB.
$http->get('/all', function (): Response {
    ini_set('memory_limit', '16M');
    $n = 0;
    Map::named('large')->range(function () use (&$n): void {
        $n++;
    });
    return Response::text((string) $n);
});

// Takes one message, of up to 64 MB, with the same hard limit.
$http->get('/socket', function (): Response {
    return Response::websocket(function (WebSocket $ws): void {
        $ws->send('ready');
        ini_set('memory_limit', '16M');
        $ws->send((string) strlen($ws->receive()->data));
    }, maxMessage: 64_000_000);
});

$http->get('/held', fn (): Response => Response::text((string) Native::call('probe.malloc_held')));

return $app;

<?php

// The leak detector and a class that a request loads whose static cannot be
// read: its declared value names a class that is not installed.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

final class Seen
{
    public static string $last = '';
}

$app = new App();
$app->threads(1)->detectLeaks();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$thread = bin2hex(random_bytes(8));

$http->get('/thread', fn (): Response => Response::text($thread));
$http->get('/load', function (): Response {
    require_once __DIR__ . '/late.php';
    return Response::text('loaded');
});
$http->get('/see', function (Request $req): Response {
    Seen::$last = $req->query('name') ?? '';
    return Response::text('seen');
});

return $app;

<?php

// Compression: $http->compress() has Go compress what the server answers for
// the clients that accept it (zstd or gzip, and Brotli where an answer is
// compressed once and kept). PHP does nothing for it, and its thread is on
// to the next request while Go compresses.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Events;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Stream;

use function Cairo\sleep;

/** A page of some 14 KB: a list of articles, as an app renders one. */
function page(): string
{
    $items = '';
    for ($i = 1; $i <= 120; $i++) {
        $items .= "<article id=\"post-{$i}\"><h2>Post number {$i}</h2><p>What the server answers is text, and text repeats itself.</p></article>\n";
    }
    return "<!DOCTYPE html>\n<html lang=\"en\"><head><title>Posts</title></head><body>\n{$items}</body></html>\n";
}

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
// skipPrivate: a signed-in user's own pages (Cache-Control private or
// no-store, to a request with a cookie or credentials) leave uncompressed.
$http->compress(skipPrivate: true);

// Compressed for a client that accepts it. The ETag is the page's: Go adds
// the encoding's name to what it sends, and takes it off what comes back.
$http->get('/page', function (Request $req): Response {
    $page = page();
    $etag = '"' . md5($page) . '"';
    if ($req->header('If-None-Match') === $etag) {
        return new Response(304, ['ETag' => $etag]);
    }
    return new Response(200, ['Content-Type' => 'text/html; charset=utf-8', 'ETag' => $etag], $page);
});

$http->get('/api', fn (): Response => Response::json(array_map(
    static fn (int $i): array => ['id' => $i, 'name' => "Product {$i}", 'in_stock' => $i % 3 !== 0],
    range(1, 200),
)));

// A large answer: 420 KB, or as many pages as the request asks for. Up to
// 4 MiB it is compressed in one piece, and past that as it is written.
$http->get('/report', fn (Request $req): Response => Response::html(
    str_repeat(page(), max(1, min(400, (int) ($req->query('pages') ?? 30)))),
));

// Too short to be worth it, and compressed already: both leave as they are.
$http->get('/short', fn (): Response => Response::text('ok'));
$http->get('/image', fn (): Response => new Response(200, ['Content-Type' => 'image/png'], "\x89PNG\r\n\x1a\n" . page()));

// A page with a secret next to text its client chose: the size of a
// compressed answer tells about both (BREACH), so this one is not compressed.
$http->get('/account', fn (Request $req): Response => new Response(200, [
    'Content-Type' => 'text/html; charset=utf-8',
    'Cache-Control' => 'private, no-transform',
], '<input name="csrf" value="' . bin2hex(random_bytes(16)) . '"><p>You searched for ' . htmlspecialchars($req->query('q') ?? '') . '</p>' . page()));

// A signed-in user's page: private to its client, and so uncompressed to a
// request with a cookie (skipPrivate above). The same page to a request
// without one is compressed.
$http->get('/me', fn (): Response => new Response(200, [
    'Content-Type' => 'text/html; charset=utf-8',
    'Cache-Control' => 'private',
], page()));

// Kept by Go for a minute: compressed once for each encoding, with Brotli
// for the clients that take it.
$http->get('/kept', fn (): Response => Response::html(page()))->cache(ttl: 60);

// The fiber waits; its thread serves the other requests meanwhile.
$http->get('/slow', function (Request $req): Response {
    sleep((float) ($req->query('wait') ?? '1'));
    return Response::html(page());
});

// A stream is compressed piece by piece: the client has the first piece
// while the handler waits to write the second.
$http->get('/stream', fn (Request $req): Response => Response::stream(function (Stream $out) use ($req): void {
    $out->write(json_encode(['piece' => 1]) . "\n");
    sleep((float) ($req->query('wait') ?? '1'));
    $out->write(json_encode(['piece' => 2]) . "\n");
}, headers: ['Content-Type' => 'application/x-ndjson']));

// Server-Sent Events are never compressed: such an answer stays open, and an
// open encoder holds memory for each client.
$http->get('/events', fn (): Response => Response::events(function (Events $events): void {
    for ($i = 1; $i <= 3; $i++) {
        $events->send(str_repeat("tick {$i} ", 100));
    }
}));

// Files are compressed by their type, like any answer.
$http->static('assets', __DIR__ . '/assets');

return $app;

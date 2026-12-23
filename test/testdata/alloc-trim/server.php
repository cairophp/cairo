<?php

// The allocator's freed memory (test/alloc_trim_test.go): answers of N KiB,
// whose buffers outside PHP's own memory are the allocator's (Go's copy of
// an answer is not: a body of 2 KiB or more is lent), and threads that are
// replaced every CAIRO_MAX_REQUESTS requests.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = (new App())->threads(2)->maxRequests((int) (getenv('CAIRO_MAX_REQUESTS') ?: 0));
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->get('/hello', fn (): Response => Response::text('hello'));
$http->get('/big/{kb}', fn (Request $req): Response => new Response(200, ['Content-Type' => 'text/plain'], str_repeat('x', 1024 * (int) $req->param('kb'))));

return $app;

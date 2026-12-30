<?php
// A handler that echoes and returns an answer too: what it returned is the
// answer, and what it echoed is not in it. plain_php_test.go serves it.

declare(strict_types=1);

use Cairo\Http\{Request, Response, Server};

Cairo\Config::concurrency(getenv('CAIRO_CONCURRENCY'));
$http = new Server(getenv('CAIRO_HTTP'));
$http->get('/value', function (Request $request): array {
    echo "beside\n";
    return ['n' => $request->query('n')];
});
$http->get('/response', function (Request $request): Response {
    header('X-Seen: 1');
    echo str_repeat('beside ', 200), "\n";
    return Response::text('n=' . $request->query('n'));
});
$http->serve();

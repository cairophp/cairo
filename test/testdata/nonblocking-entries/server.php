<?php

// An extension that takes turns, with one function of it that is
// concurrent: the entry that names a function counts for it, whichever of
// the two the app listed first (CAIRO_NB_ORDER).

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = new App();
$entries = [['sockets'], ['sockets:socket_read']];
foreach (getenv('CAIRO_NB_ORDER') === 'function-first' ? array_reverse($entries) : $entries as $entry) {
    $app->nonBlocking($entry, concurrent: $entry === ['sockets:socket_read']);
}
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

// Sends ?secs= on a line to ?addr= and reads the line that comes back,
// with socket_read() or, for ?with=recv, with socket_recv().
$http->get('/ask', function (Request $req): Response {
    [$host, $port] = explode(':', (string) $req->query('addr'));
    $socket = socket_create(AF_INET, SOCK_STREAM, SOL_TCP);
    if ($socket === false || !socket_connect($socket, $host, (int) $port)) {
        return Response::text('no connection', 502);
    }
    socket_write($socket, ($req->query('secs') ?? '1') . "\n");
    if ($req->query('with') === 'recv') {
        socket_recv($socket, $line, 5, MSG_WAITALL);
    } else {
        $line = socket_read($socket, 100, PHP_NORMAL_READ);
    }
    socket_close($socket);
    return Response::text(trim((string) $line));
});

return $app;

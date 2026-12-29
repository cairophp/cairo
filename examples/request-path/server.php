<?php

// What a handler gets of a request's path. Request::path() and the route's
// parameters are decoded: a handler compares them and uses them as they
// are. REQUEST_URI, which the superglobals of isolated mode and the
// framework adapters have, is the path as the client wrote it, as under
// every PHP server: an app prints it, and decodes it once itself.
//
// A parameter of one part ({name}) never holds a slash, and no parameter
// holds a part that goes up (".."): such a path matches no route. So the
// file below is always one of this directory's.

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

Config::concurrency(getenv('CAIRO_CONCURRENCY') ?: 'fibers');
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/files/{name}', static function (Request $req): Response {
    $file = __DIR__ . '/files/' . $req->param('name');
    return is_file($file) ? Response::text((string) file_get_contents($file)) : Response::text('no such file', 404);
});

$seen = static fn (Request $req): Response => Response::json([
    'path' => $req->path(),
    'top' => $req->param('top'),
    'rest' => $req->param('rest'),
    'request_uri' => $_SERVER['REQUEST_URI'] ?? null,   // isolated mode
    'path_info' => $_SERVER['PATH_INFO'] ?? null,
]);
$http->get('/tree/{top}', $seen);
$http->get('/tree/{top}/{rest...}', $seen);

$http->serve();

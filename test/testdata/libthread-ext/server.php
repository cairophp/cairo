<?php

// The library functions that the binary defines, each called on a thread
// that the extension starts for the call: the functions are those of
// libthread.c beside this file.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ping', fn (): Response => Response::text('pong'));

// The calls of the group ?n=: its names, then what it tells.
$http->get('/call', function (Request $req): Response {
    $group = (int) $req->query('n');
    return Response::text(libthread_names()[$group] . ' ' . var_export(libthread_call($group), true) . "\n");
});

return $app;

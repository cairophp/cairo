<?php

// The waits of an extension that the app lists, which no function of PHP's
// own makes: the functions are those of waits.c beside this file.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Context\DeadlineExceeded;
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = new App();
$app->nonBlocking(['waits']);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ping', fn (): Response => Response::text('pong'));

// A record lock on ?file=, which another process may hold one on, waited
// for ?within= seconds at most: fcntl()'s, or with ?lockf=1 lockf()'s.
$http->get('/lock', function (Request $req, Context $ctx): Response {
    $file = fopen((string) $req->query('file'), 'r+');
    $lockf = $req->query('lockf') === '1';
    $start = hrtime(true);
    try {
        $errno = $ctx->withTimeout((float) ($req->query('within') ?? '5'))->run(static fn (): int => waits_record_lock($file, $lockf));
    } catch (DeadlineExceeded) {
        $errno = 'deadline';
    }
    return Response::json(['errno' => $errno, 'waited' => (hrtime(true) - $start) / 1e9]);
});

// An epoll of the extension's own, which has an event after ?ms=.
$http->get('/epoll', function (Request $req): Response {
    $start = hrtime(true);
    $events = waits_epoll((int) $req->query('ms'));
    return Response::json(['events' => $events, 'waited' => (hrtime(true) - $start) / 1e9]);
});

return $app;

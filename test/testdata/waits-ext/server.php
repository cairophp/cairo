<?php

// The waits of an extension that the app lists, which no function of PHP's
// own makes: the functions are those of waits.c beside this file.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Context\DeadlineExceeded;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;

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

// A fiber waits inside the extension for the connection to ?addr=, for
// 0.5 s at most, and this one closes that connection under it after 0.1 s.
$http->get('/closed', function (Request $req): Response {
    $connection = stream_socket_client('tcp://' . $req->query('addr'));
    $start = hrtime(true);
    $waiter = async(static fn (): int => waits_poll($connection, 500));
    Cairo\sleep(0.1);
    fclose($connection);
    $closed = (hrtime(true) - $start) / 1e9;
    return Response::json(['poll' => await($waiter), 'closed' => $closed, 'took' => (hrtime(true) - $start) / 1e9]);
});

return $app;

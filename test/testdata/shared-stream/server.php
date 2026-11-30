<?php

// A connection that fibers share, kept by a client in C that closes it when
// a read fails (waits_line() of testdata/waits-ext), as a Redis client does.
// ?addr= reads a number of seconds, waits that long and answers "pong".

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ping', fn (): Response => Response::text('pong'));

// Two fibers ask on one connection, whose answers take 0.4s. The second is
// refused the socket, so the client closes the stream under the first, which
// waits in a read of it: that read ends then, long before the stream's 1s.
$http->get('/client', function (Request $req): Response {
    $conn = stream_socket_client('tcp://' . $req->query('addr'), $errno, $error, 5);
    if ($conn === false) {
        throw new RuntimeException("connect: $error");
    }
    stream_set_timeout($conn, 1);
    $ask = static function () use ($conn): string|false {
        try {
            fwrite($conn, "0.4\n");
            return waits_line($conn);
        } catch (Throwable $e) {
            return $e->getMessage();
        }
    };
    $start = microtime(true);
    $first = async($ask);
    $second = async($ask);
    return Response::json([
        'first' => await($first),
        'second' => await($second),
        'took' => round(microtime(true) - $start, 2),
        'open' => is_resource($conn),
    ]);
});

return $app;

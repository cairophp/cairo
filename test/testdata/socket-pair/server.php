<?php

// The ends of a socket pair, read and written with PHP's stream functions:
// the pair of stream_socket_pair() and the 'socket' of proc_open().

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: '127.0.0.1:8080');

$http->get('/ping', fn (): Response => Response::text('pong'));

// Two tasks of one request talk over a pair: each reads what the other
// wrote, so each has to wait while the other runs.
$http->get('/talk', function (): Response {
    [$mine, $theirs] = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0);
    $echo = async(function () use ($theirs): int {
        $lines = 0;
        while (($line = fgets($theirs)) !== false && $line !== "bye\n") {
            fwrite($theirs, strtoupper($line));
            $lines++;
        }
        return $lines;
    });
    $got = [];
    foreach (['one', 'two', 'three'] as $word) {
        fwrite($mine, "$word\n");
        $got[] = rtrim((string) fgets($mine));
    }
    fwrite($mine, "bye\n");
    return Response::json(['got' => $got, 'echoed' => await($echo)]);
});

// A read on a pair that nobody writes to: the stream's own timeout of
// ?ms= ends it.
$http->get('/quiet', function (Request $req): Response {
    [$mine, $theirs] = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0);
    stream_set_timeout($mine, 0, (int) ($req->query('ms') ?? '500') * 1000);
    $read = fread($mine, 16);
    return Response::json([
        'read' => $read,
        'timed_out' => stream_get_meta_data($mine)['timed_out'],
        'kept' => is_resource($theirs),
    ]);
});

// A child that writes to a socket of proc_open() after ?ms=.
$http->get('/child', function (Request $req): Response {
    $secs = (int) ($req->query('ms') ?? '500') / 1000;
    $child = proc_open(['sh', '-c', sprintf('sleep %.2F; echo done', $secs)], [1 => ['socket']], $pipes);
    $out = stream_get_contents($pipes[1]);
    fclose($pipes[1]);
    return Response::json(['out' => trim((string) $out), 'exit' => proc_close($child)]);
});

return $app;

<?php

// Writes `bytes` bytes to a TLS server and closes the stream: a script that
// then ends, and a server that does it in a request.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

function send(string $addr, string $ca, int $bytes): int
{
    $tls = stream_context_create(['ssl' => ['cafile' => $ca, 'peer_name' => '127.0.0.1']]);
    $stream = stream_socket_client('tls://' . $addr, $code, $error, 10, STREAM_CLIENT_CONNECT, $tls);
    if ($stream === false) {
        throw new RuntimeException($error);
    }
    $data = str_repeat('a', $bytes);
    for ($sent = 0; $sent < $bytes; $sent += $n) {
        $n = fwrite($stream, substr($data, $sent));
        if ($n === false || $n === 0) {
            break;
        }
    }
    fclose($stream);
    return $sent;
}

if (PHP_SAPI === 'cli') {
    echo send($argv[1], $argv[2], (int) $argv[3]);
    return;
}

$app = new App();
$app->http(getenv('CAIRO_HTTP') ?: ':8080')->get('/send', fn (Request $req): Response => Response::text(
    (string) send($req->query('addr') ?? '', $req->query('ca') ?? '', (int) $req->query('bytes')),
));
return $app;

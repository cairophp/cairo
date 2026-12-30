<?php

declare(strict_types=1);

// Copies from one stream to another, which PHP 8.6 leaves to the kernel,
// with a slow end each, beside a task that ticks.

use function Cairo\async;
use function Cairo\await;
use function Cairo\go;
use function Cairo\sleep;

require __DIR__ . '/ticker.php';

const BIG = 3_000_000; // more than a pipe or a socket holds

$file = tempnam(sys_get_temp_dir(), 'cairo-copy-');
$server = stream_socket_server('tcp://127.0.0.1:0');
$address = stream_socket_get_name($server, false);
go(function () use ($server): void { // one byte in three pieces, slowly
    while ($client = stream_socket_accept($server, 60)) {
        go(function () use ($client): void {
            while (trim((string) fgets($client)) !== '') {
            }
            fwrite($client, "HTTP/1.0 200 OK\r\nContent-Length: 3\r\n\r\n");
            foreach (['a', 'b', 'c'] as $piece) {
                sleep(0.1);
                fwrite($client, $piece);
            }
            fclose($client);
        });
    }
});

function big(string $file): mixed
{
    file_put_contents($file, str_repeat('y', BIG));

    return fopen($file, 'r');
}

beside('copy() of a download', fn () => [copy("http://$address/", $file), file_get_contents($file)]);
beside('a socket to a file', function () use ($address, $file): array {
    $socket = stream_socket_client("tcp://$address");
    fwrite($socket, "GET / HTTP/1.0\r\n\r\n");

    return [stream_copy_to_stream($socket, fopen($file, 'w')) > 3, str_ends_with(file_get_contents($file), 'abc')];
});
beside('a child to a file', function () use ($file): array {
    child('sleep 0.2; echo a; sleep 0.2; echo b', [1 => ['pipe', 'w']], $pipes);

    return [stream_copy_to_stream($pipes[1], fopen($file, 'w')), file_get_contents($file)];
});
beside('a file to a slow child', function () use ($file): array {
    child('sleep 0.3; wc -c', [0 => ['pipe', 'r'], 1 => ['pipe', 'w']], $pipes);
    $copied = stream_copy_to_stream(big($file), $pipes[0]);
    fclose($pipes[0]);

    return [$copied, (int) stream_get_contents($pipes[1])];
});
beside('a file to a slow socket', function () use ($file): array {
    [$here, $there] = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0);
    $read = 0;
    $reader = async(function () use ($there, &$read): void {
        sleep(0.3);
        while (($part = fread($there, 65536)) !== '' && $part !== false) {
            $read += strlen($part);
        }
    });
    $copied = stream_copy_to_stream(big($file), $here);
    fclose($here);
    await($reader);

    return [$copied, $read];
});
beside('a child to a slow child', function (): array {
    child('head -c ' . BIG . ' /dev/zero', [1 => ['pipe', 'w']], $from);
    child('sleep 0.3; wc -c', [0 => ['pipe', 'r'], 1 => ['pipe', 'w']], $to);
    $copied = stream_copy_to_stream($from[1], $to[0]);
    fclose($to[0]);

    return [$copied, (int) stream_get_contents($to[1])];
});
unlink($file);
exit(0);

<?php

declare(strict_types=1);

// PHP's own functions for a server on a Unix socket and for its clients. The
// waits of the clients (0.2 s each) are their fibers' alone.

use Cairo\Sync\WaitGroup;

$path = sys_get_temp_dir() . '/cairo-unix-' . getmypid() . '.sock';
$server = stream_socket_server("unix://$path", $errno, $error);
echo $server ? "listens\n" : "$error\n";

/** Sends a line to the server and returns its answer. */
$ask = static function (string $line, int $flags) use ($path): string {
    $client = stream_socket_client("unix://$path", $errno, $error, 5, $flags);
    fwrite($client, "$line\n");
    return trim((string) fgets($client));
};
$answer = static function ($client, float $after): void {
    $line = trim((string) fgets($client));
    \Cairo\sleep($after);
    fwrite($client, "answer to $line\n");
    fclose($client);
};

if (getenv('CAIRO_SCHEDULER') === 'off') {   // PHP's functions wait with the thread
    foreach (['plain' => STREAM_CLIENT_CONNECT, 'async' => STREAM_CLIENT_CONNECT | STREAM_CLIENT_ASYNC_CONNECT] as $line => $flags) {
        $client = stream_socket_client("unix://$path", $errno, $error, 5, $flags);
        fwrite($client, "$line\n");
        $answer(stream_socket_accept($server), 0.0);
        echo fgets($client);
    }
    unlink($path);
    exit;
}

$start = microtime(true);
$tasks = new WaitGroup();
$tasks->go(function () use ($server, $tasks, $answer): void {
    for ($i = 0; $i < 20; $i++) {
        $client = stream_socket_accept($server, 5);
        $tasks->go($answer, $client, 0.2);
    }
});
$answers = [];
for ($i = 0; $i < 20; $i++) {
    $tasks->go(function () use ($i, $ask, &$answers): void {
        $answers[] = $ask((string) $i, $i % 2 ? STREAM_CLIENT_CONNECT : STREAM_CLIENT_CONNECT | STREAM_CLIENT_ASYNC_CONNECT);
    });
}
$tasks->wait();
sort($answers, SORT_NATURAL);
echo count(array_unique($answers)), ' answers, the last: ', end($answers), "\n";
echo microtime(true) - $start < 2 ? "side by side\n" : "one after another\n";
unlink($path);

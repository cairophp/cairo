<?php

// getNotify() in two fibers of a thread at once, and what a fiber's own
// wait is afterwards. With the hooks of PHP's sockets off, a read that
// waits holds the thread: that is what this server is asked to show, before
// and after two fibers waited in getNotify() and came back in the order
// they went in.

declare(strict_types=1);

use Cairo\App;
use Cairo\Hook;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;

$app = (new App())->threads(1)->hooks(Hook::ALL & ~(Hook::SOCKETS | Hook::CONNECT))->timeSlice(0);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$listen = static function (int $ms): void {
    $pdo = new PDO((string) getenv('CAIRO_TEST_PGSQL'), (string) getenv('CAIRO_TEST_PGSQL_USER'), (string) getenv('CAIRO_TEST_PGSQL_PASSWORD'));
    $pdo->exec('LISTEN nothing_comes');
    $pdo->pgsqlGetNotify(PDO::FETCH_ASSOC, $ms);
};

// Answers the longest time between two ticks of a task while another task
// read from a socket that sends nothing for 400 ms.
$http->get('/read', static function (Request $req) use ($listen): Response {
    $overlap = $req->query('overlap') !== null;
    $ticks = [];
    $reading = [0.0, 0.0];
    $first = async(static function () use ($overlap, $listen, &$reading): void {
        if ($overlap) {
            $listen(200);        // in first, back first
        }
        Cairo\sleep(0.3);        // until the second one is back too
        $server = stream_socket_server('tcp://127.0.0.1:0');
        $client = stream_socket_client('tcp://' . stream_socket_get_name($server, false));
        stream_set_timeout($client, 0, 400000);
        $reading[0] = microtime(true);
        fread($client, 1);
        $reading[1] = microtime(true);
    });
    $second = async(static function () use ($overlap, $listen): void {
        if ($overlap) {
            $listen(400);        // in second, back second
        }
    });
    $ticker = async(static function () use (&$ticks): void {
        for ($i = 0; $i < 24; $i++) {
            Cairo\sleep(0.05);
            $ticks[] = microtime(true);
        }
    });
    await($first);
    await($second);
    await($ticker);
    $gap = 0.0;
    for ($i = 1; $i < count($ticks); $i++) {
        if ($ticks[$i] > $reading[0] && $ticks[$i - 1] < $reading[1]) {
            $gap = max($gap, $ticks[$i] - $ticks[$i - 1]);
        }
    }
    return Response::json(['read_ms' => (int) (($reading[1] - $reading[0]) * 1000), 'gap_ms' => (int) ($gap * 1000)]);
});

return $app;

<?php

// A program that stops in an order of its own, as a Go program does: first
// the server that takes the jobs, then the worker, once it has done the last
// of them. Without this, Cairo stops the servers by itself (server.php).
//
//     cairo run examples/run/shutdown.php
//     curl -X POST 'localhost:8080/jobs/7'
//     kill -TERM $(pidof cairo)      # or Ctrl-C

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Signal;
use Cairo\Sync\WaitGroup;

use function Cairo\go;

$jobs = Channel::named('jobs', 1000);

$api = new Server(getenv('CAIRO_HTTP') ?: ':8080');
$api->post('/jobs/{id}', function (Request $req) use ($jobs): Response {
    $jobs->send((int) $req->param('id'));
    return Response::text("queued\n");
});

$worker = new WaitGroup();
$worker->go(function () use ($jobs): void {
    foreach ($jobs as $id) {   // ends once the channel is closed and empty
        usleep(200_000);
        echo "job $id is done\n";
    }
});

$stop = new Channel(1);
Signal::notify($stop, Signal::TERM, Signal::INT);
go(fn () => $api->serve());

echo $stop->recv()->name, ": no new jobs\n";
$api->shutdown();    // the requests in flight are answered
$jobs->close();
$worker->wait();
echo "every job is done\n";

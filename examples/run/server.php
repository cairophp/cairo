<?php

// A program with servers, as a Go program has them: the file runs once, from
// top to bottom, each server is an object of its own, and serve() waits until
// it has stopped. Two HTTP servers and a gRPC server here, and a task that
// works beside them.
//
//     cairo run examples/run/server.php
//     curl 'localhost:8080/orders/7'
//     curl localhost:8081/stats
//
// The requests run on threads of their own, which have a copy of each handler
// and of what it uses. What they all share has a name.

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Context;
use Cairo\Grpc;
use Cairo\Http;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Sync\Atomic;
use Shop\StockInterface;
use Shop\StockReply;
use Shop\StockRequest;

use function Cairo\go;

require __DIR__ . '/gen/autoload.php';

final class Stock implements StockInterface
{
    public function Get(StockRequest $request, Context $ctx): StockReply
    {
        return new StockReply(id: $request->id, left: 100 - $request->id);
    }
}

echo "starting\n";   // printed once

$shop = getenv('SHOP') ?: 'Cairo shop';      // each thread has a copy
$seen = Atomic::named('seen', 0);            // one for all threads
$orders = Channel::named('orders', 100);

$api = new Http\Server(getenv('CAIRO_HTTP') ?: ':8080');
$api->get('/', fn (): Response => Response::text($shop));
$api->get('/orders/{id}', function (Request $req) use ($orders): Response {
    $orders->send((int) $req->param('id'));   // the task below has it
    return Response::json(['queued' => (int) $req->param('id')]);
});
$api->get('/wait', function (): Response {
    sleep(1);
    return Response::text('waited');
});

$admin = new Http\Server(getenv('CAIRO_ADMIN') ?: ':8081');
$admin->get('/stats', fn (): Response => Response::json(['orders' => $seen->load()]));

$grpc = new Grpc\Server(getenv('CAIRO_GRPC') ?: ':9000');
$grpc->service(Stock::class);

// One task for the whole program, whatever number of threads answers.
go(function () use ($orders, $seen): void {
    foreach ($orders as $id) {
        echo "order $id\n";
        $seen->add(1);
    }
});

go(fn () => $admin->serve());
go(fn () => $grpc->serve());
$api->serve();   // waits here until the process is told to stop

echo "stopped\n";

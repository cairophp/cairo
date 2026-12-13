<?php

// A phpredis client that the tasks of a request share, on an app that
// says nothing of the extension: redis.c beside this file stands in for
// phpredis.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: '127.0.0.1:8080');

$http->get('/ping', fn (Request $req, Context $ctx): Response => Response::text('pong'));

// ?addr= is a server that answers each line after a while, ?own=1 gives
// each task a client of its own. Each task's two answers, in the tasks'
// order.
$http->get('/shared', function (Request $req, Context $ctx): Response {
    $own = $req->query('own') === '1';
    $addr = (string) $req->query('addr');
    $shared = new RedisStandIn($addr);
    $tasks = [];
    foreach (['a', 'b', 'c', 'd', 'e', 'f'] as $name) {
        $tasks[] = async(function () use ($addr, $own, $shared, $name): array {
            $client = $own ? new RedisStandIn($addr) : $shared;

            return [$client->ask($name . '1'), $client->ask($name . '2')];
        });
    }

    return Response::json(array_map(await(...), $tasks));
});

return $app;

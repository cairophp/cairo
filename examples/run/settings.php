<?php

// The settings of a program: Cairo\Config sets what is the whole process's
// (its threads, its limits, what watches the requests), and a server object
// what is that server's. The same settings can stand in cairo.yml.
//
//     cairo run examples/run/settings.php
//     curl localhost:8080/
//     curl localhost:8080/report    # logged as a slow request

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Response;
use Cairo\Http\Server;

// Before the first serve(): the PHP threads start with what is set by then.
Config::threads(2);
Config::maxMemory('256M');       // a thread past it is replaced by a new one
Config::maxInFlight(200);        // for each thread; more requests wait
Config::maxQueueWait(5);         // and get a 503 after that time
Config::slowRequests(0.2);       // logged, with where their time went

$api = new Server(getenv('CAIRO_HTTP') ?: ':8080');
$api->compress();                // this server's own

$api->get('/', fn (): Response => Response::text('hello'));
$api->get('/report', function (): Response {
    sleep(1);
    return Response::text('done');
});
$api->get('/late', function (): Response {
    try {
        Config::threads(4);      // a request is too late, and on a thread of its own
    } catch (LogicException $e) {
        return Response::text($e->getMessage(), 409);
    }
    return Response::text('set');
});

$api->serve();

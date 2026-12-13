<?php

// An extension that keeps its own data for each fiber in PHP's reserved
// pointers, as a tracer does (tracer.c beside this file), on a server
// whose fibers wait.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;
use function Cairo\sleep;

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: '127.0.0.1:8080');

$http->get('/handles', fn (Request $req, Context $ctx): Response => Response::json(tracer_handles()));

// What the extension counted for the request's fiber before and after it
// waited, with a task of its own that waits beside it and an output buffer
// that it leaves open meanwhile.
$http->get('/wait', function (Request $req, Context $ctx): Response {
    $before = tracer_switches();
    ob_start();
    echo 'kept';
    $task = async(function (): int {
        sleep(0.05);

        return tracer_switches();
    });
    sleep(0.1);
    $kept = ob_get_clean();

    return Response::json(['before' => $before, 'after' => tracer_switches(), 'task' => await($task), 'kept' => $kept]);
});

return $app;

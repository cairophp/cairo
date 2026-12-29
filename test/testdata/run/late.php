<?php

// Requests whose code runs on after their client had its answer, or has left.

use Cairo\Channel;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

use function Cairo\go;

$seconds = (float) $argv[1];
$late = function () use ($seconds): void {
    Cairo\sleep($seconds);
    error_log('all of it ran');
};
$s = new Server(getenv('CAIRO_HTTP'));
$s->get('/', fn () => Response::text('up'));
$s->get('/left', function (Request $r, Context $ctx) use ($late) {
    $ctx->withoutCancel(60)->run($late);
    return Response::text('nobody reads this');
});
$s->get('/deferred', function (Request $r, Context $ctx) use ($late) {
    $ctx->defer($late);
    return Response::text('answered');
});
$s->get('/task', function (Request $r, Context $ctx) use ($seconds) {
    go(function () use ($ctx, $seconds): void {
        try {
            $ctx->withoutCancel($seconds)->run(fn () => Channel::named('nobody sends')->recv());   // a wait in Go
        } catch (Context\DeadlineExceeded) {
            error_log('all of it ran');
        }
    });
    return Response::text('answered');
});
$s->get('/sleeps', function (Request $r, Context $ctx) use ($late) {
    go(fn () => $ctx->withoutCancel(60)->run($late));   // a wait on the thread
    return Response::text('answered');
});
go(fn () => Channel::named('nobody sends')->recv());   // the program's own: it ends with the program
$s->serve();
echo "the end\n";

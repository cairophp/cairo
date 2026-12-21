<?php

// Cairo\Pool and cancellation: a request cancelled while it holds a
// connection drops it instead of giving it back, since the wait it was in
// may have cut a reply short.

declare(strict_types=1);

use Cairo\Context;
use Cairo\Context\DeadlineExceeded;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Pool;

use function Cairo\sleep;

return function ($http): void {
    $opened = new stdClass();
    $opened->n = 0;
    $pool = new Pool(function () use ($opened): stdClass {
        $opened->n++;
        return new stdClass();
    }, max: 1);

    // Holds the connection for 5s: with() for ?mode=with, get() otherwise.
    $http->get('/pool/hold', function (Request $req) use ($pool): Response {
        if ($req->query('mode') === 'with') {
            $pool->with(fn () => sleep(5));
        } else {
            $pool->get();
            sleep(5);
        }
        return Response::text('held');
    });

    $http->get('/pool/hold-stats', fn (): Response => Response::json(['opened' => $opened->n] + $pool->stats()));

    // A connection given back with put() inside a context of run() whose
    // deadline ended its wait is dropped, not handed out again.
    $timed = new Pool(fn (): stdClass => new stdClass(), max: 1);
    $http->get('/pool/put-after-deadline', function (Request $req, Context $ctx) use ($timed): Response {
        try {
            $ctx->withTimeout(0.05)->run(function () use ($timed): void {
                $timed->get();
                try {
                    sleep(5);
                } finally {
                    $timed->put();
                }
            });
        } catch (DeadlineExceeded) {
        }
        return Response::json($timed->stats());
    });
};

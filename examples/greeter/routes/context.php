<?php

// Derived contexts: withTimeout(), withCancel() and run(), done() of a
// derived context in select(), a Go operation that ends with its context,
// cleanup under withoutCancel() after the request's context ended, and
// values from Go middleware.

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;
use function Cairo\Net\dial;
use function Cairo\select;
use function Cairo\sleep;

return function ($http): void {
    // A 0.2s budget for one step of the request; the request itself goes on.
    $http->get('/ctx/with-timeout', function (Request $req, Context $ctx): Response {
        $start = microtime(true);
        $child = $ctx->withTimeout(0.2);
        $out = $child->run(function (Context $c): string {
            try {
                sleep(1);
                return 'slept';
            } catch (Context\DeadlineExceeded) {
                return 'timed out';
            }
        });
        $took = microtime(true) - $start;
        sleep(0.05);   // the request's own context is still live
        return Response::json([
            'step' => $out,
            'took' => round($took, 2),
            'child_err' => $child->err() ? $child->err()::class : null,
            'parent_err' => $ctx->err() ? $ctx->err()::class : null,
            'child_remaining' => $child->remaining(),
            'nested' => $ctx->withTimeout(5)->withTimeout(0.1)->remaining() <= 0.1,
        ]);
    });

    // cancel() ends an async() task started under the context, and closes
    // its done() channel for a fiber waiting in select().
    $http->get('/ctx/cancel', function (Request $req, Context $ctx): Response {
        $c = $ctx->withCancel();
        $task = $c->run(fn () => async(function (): string {
            sleep(5);
            return 'finished';
        }));
        async(function () use ($c): void {
            sleep(0.1);
            $c->cancel();
        });
        $start = microtime(true);
        [$key, , $ok] = select(['never' => new Channel(), 'done' => $c->done()]);
        try {
            $result = await($task);
        } catch (Context\Canceled $e) {
            $result = $e::class;
        }
        try {
            $ctx->cancel();
        } catch (LogicException) {
            $cancelRequest = 'refused';
        }
        return Response::json([
            'select' => [$key, $ok],
            'waited' => round(microtime(true) - $start, 2),
            'task' => $result,
            'err' => $c->err() ? $c->err()::class : null,
            'parent_err' => $ctx->err() ? $ctx->err()::class : null,
            'cancel_request' => $cancelRequest ?? 'allowed',
        ]);
    });

    // done() of a derived context closes at its deadline, even for a fiber
    // waiting under the request's own context.
    $http->get('/ctx/done-deadline', function (Request $req, Context $ctx): Response {
        $d = $ctx->withTimeout(0.15);
        $start = microtime(true);
        [$key, , $ok] = select(['never' => new Channel(), 'done' => $d->done()]);
        return Response::json(['select' => [$key, $ok], 'waited' => round(microtime(true) - $start, 2)]);
    });

    // A Go operation in flight (here a read from ?addr=, a server that reads
    // a number of seconds, waits that long and answers "pong") ends with the
    // context it was asked under: at the deadline of
    // withTimeout(), or when another fiber calls cancel() on the context or
    // on one it derives from. Under a context that has ended it does not
    // start, and the request's own context goes on through all of it.
    $http->get('/ctx/go-operation', function (Request $req, Context $ctx): Response {
        $addr = (string) $req->query('addr');
        $ask = static function () use ($addr): string {
            $conn = dial('tcp', $addr);
            $conn->write("0.6\n");
            return trim((string) $conn->readLine());
        };
        $get = static function (Context $c) use ($ask): array {
            $start = microtime(true);
            try {
                $how = 'answered ' . $c->run($ask);
            } catch (Context\ContextException $e) {
                $how = $e::class;
            }
            return [$how, round(microtime(true) - $start, 2)];
        };
        $cancelSoon = static function (Context $c): Context {
            async(function () use ($c): void {
                sleep(0.1);
                $c->cancel();
            });
            return $c;
        };
        $deadline = $get($ctx->withTimeout(0.15));
        $canceled = $get($c = $cancelSoon($ctx->withCancel()));
        return Response::json([
            'deadline' => $deadline,
            'canceled' => $canceled,
            'ended' => $get($c),
            'parent_canceled' => $get($cancelSoon($ctx->withCancel())->withTimeout(30)),
            'request' => $get($ctx->withTimeout(30)->withCancel())[0],
            'request_err' => $ctx->err() ? $ctx->err()::class : null,
        ]);
    });

    // A task that nobody awaited does not wait on: the request's context ends
    // once the request is answered, and the task's sleep with it. The second
    // route tells how that sleep ended.
    $left = Channel::named('ctx.left-running', 1);
    $http->get('/ctx/left-running', function () use ($left): Response {
        async(function () use ($left): void {
            try {
                sleep(30);
                $left->trySend('slept');
            } catch (Context\Canceled $e) {
                $left->trySend($e::class);
            }
        });
        return Response::text("answered\n");
    });
    $http->get('/ctx/left-running/ended', function (Request $req, Context $ctx) use ($left): Response {
        return Response::json(['task' => $ctx->withTimeout(5)->run(static fn (): string => $left->recv())]);
    });

    // Cleanup after the request's context has ended (its client left): the
    // context refuses every wait from then on, and withoutCancel() gives the
    // goodbye a time of its own. The second route tells how each went.
    $bye = Channel::named('ctx.without-cancel', 1);
    $http->get('/ctx/without-cancel', function (Request $req, Context $ctx) use ($bye): Response {
        $addr = (string) $req->query('addr');
        $ask = static function (Context $c, string $secs) use ($addr): array {
            $start = microtime(true);
            try {
                $how = 'answered ' . $c->run(static function () use ($addr, $secs): string {
                    $conn = dial('tcp', $addr);
                    $conn->write($secs . "\n");
                    return trim((string) $conn->readLine());
                });
            } catch (Context\ContextException $e) {
                $how = $e::class;
            }
            return [$how, round(microtime(true) - $start, 2)];
        };
        Context::set('who', 'the request');
        try {
            sleep(30);
        } catch (Context\Canceled $e) {
            $bye->trySend([
                'ended' => $ask($ctx, '0'),
                'cleanup' => $ask($ctx->withoutCancel(2), '0.05'),
                'too_long' => $ask($ctx->withoutCancel(0.1), '0.6'),
                'value' => $ctx->withoutCancel(1)->run(static fn (): mixed => Context::get('who')),
            ]);
            throw $e;
        }
        return Response::text("slept\n");
    });
    $http->get('/ctx/without-cancel/said', function (Request $req, Context $ctx) use ($bye): Response {
        return Response::json($ctx->withTimeout(5)->run(static fn (): array => $bye->recv()));
    });

    // withoutCancel() bounds what runs under it: it takes no time that is
    // not finite.
    $http->get('/ctx/without-cancel/forever', function (Request $req, Context $ctx): Response {
        try {
            $ctx->withoutCancel(INF);
        } catch (ValueError $e) {
            return Response::text("refused\n");
        }
        return Response::text("made\n");
    });

    // A time that the thread's clock cannot count to, which is how code says
    // "never" (INF, PHP_INT_MAX, a date in the year 9999), is no deadline:
    // what runs under such a context waits and reaches Go (?addr=, the
    // server of /ctx/go-operation) as under withCancel(), and cancel() still
    // ends it. withoutCancel() counts such a time as its longest. A time
    // that the clock does count ends the context, as before.
    $http->get('/ctx/long-times', function (Request $req, Context $ctx): Response {
        $addr = (string) $req->query('addr');
        $under = static function (Context $c) use ($addr): array {
            try {
                $how = $c->run(static function () use ($addr): string {
                    sleep(0.01);
                    $conn = dial('tcp', $addr);
                    $conn->write("0\n");
                    return trim((string) $conn->readLine());
                });
            } catch (Context\ContextException $e) {
                $how = $e::class;
            }
            return [$how, $c->err() ? $c->err()::class : null, $c->deadline() === null, $c->remaining() > 1];
        };
        $canceled = $ctx->withTimeout(INF);
        $canceled->cancel();
        return Response::json([
            'ten billion seconds' => $under($ctx->withTimeout(1e10)),
            'PHP_INT_MAX seconds' => $under($ctx->withTimeout(PHP_INT_MAX)),
            'INF' => $under($ctx->withTimeout(INF)),
            'the year 9999' => $under($ctx->withDeadline(new DateTimeImmutable('9999-12-31'))),
            'under five seconds' => $under($ctx->withTimeout(5)->withTimeout(1e10)),
            'cleanup, ten billion seconds' => $under($ctx->withoutCancel(1e10)),
            'cleanup, PHP_INT_MAX seconds' => $under($ctx->withoutCancel(PHP_INT_MAX)),
            'canceled' => $under($canceled),
            'a millisecond' => $under($ctx->withTimeout(0.001)),
        ]);
    });

    // A value set by Go middleware (Middleware::requestId()).
    $http->get('/ctx/value', fn (Request $req, Context $ctx): Response => Response::json([
        'request_id' => $ctx->value('request_id'),
        'header' => $req->header('X-Request-Id'),
        'missing' => $ctx->value('nope', 'default'),
    ]));
};

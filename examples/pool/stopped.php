<?php

// A pool keeps its count when the code that has a connection does not come
// back the usual way: stopped at the request's deadline, which runs no
// finally, or under a context of Context::run().

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\{Request, Response};
use Cairo\Middleware;
use Cairo\Pool;

use function Cairo\async;
use function Cairo\await;
use function Cairo\sleep;

/** Stands in for a database connection: the n-th that its thread opened. */
final class Conn
{
    public static int $opened = 0;
    public static int $deferred = 0;
    public readonly int $n;

    public function __construct()
    {
        $this->n = ++self::$opened;
    }
}

/** A loop that catches everything: only the second stop, which unwinds, ends it. */
function spin(): never
{
    while (true) {
        try {
            for ($i = 0; $i < 1_000_000_000; $i++) {
            }
        } catch (\Throwable) {
        }
    }
}

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080')->use(Middleware::timeout(0.5));

$pool = new Pool(static fn (): Conn => new Conn(), max: 2, acquireTimeout: 0.3);
$never = new Pool(static fn (): Conn => spin(), max: 2, acquireTimeout: 0.3);
$patient = new Pool(static fn (): Conn => new Conn(), max: 1);

$http->get('/stats', static fn (Request $req): Response => Response::json(
    (['never' => $never, 'patient' => $patient][$req->query('of')] ?? $pool)->stats() + ['opened' => Conn::$opened, 'deferred' => Conn::$deferred],
));

// get() and defer() under a context of run(): both are the fiber's, and end
// with the request. With ?late the context runs out while the connection is
// in use: that one is dropped, and the next get() has another.
$http->get('/scoped', static function (Request $req, Context $ctx) use ($pool): Response {
    $inside = $ctx->withTimeout(0.1)->run(static function () use ($pool, $req): int {
        Context::defer(static function (): void {
            Conn::$deferred++;
        });
        $conn = $pool->get();
        if ($req->query('late') !== null) {
            try {
                sleep(0.3);
            } catch (Context\DeadlineExceeded) {
            }
        }
        return $conn->n;
    });
    return Response::json(['inside' => $inside, 'after' => $pool->get()->n]);
});

// Code that never comes back: with()'s callback, the factory, or a loop that
// is inside the pool's own code most of the time.
$http->get('/stuck', static function (Request $req) use ($pool, $never): Response {
    match ($req->query('in')) {
        'callback' => $pool->with(static fn (Conn $conn) => spin()),
        'factory' => $never->get(),
        default => null,
    };
    while (true) {
        try {
            $pool->with(static fn (Conn $conn): int => $conn->n);
        } catch (\Throwable) {
        }
    }
});

// A request that has the pool's one connection and waits for a task that asks
// for one: nothing gives a connection back, and the pool has no time of its
// own for a wait, so the request's deadline is what ends it.
$http->get('/circle', static function () use ($patient): Response {
    $patient->get();
    return Response::json(['n' => await(async(static fn (): int => $patient->get()->n))]);
});

// Requests that wait for a connection while others pass their deadline with
// one: a connection is handed over at the moment its taker is stopped.
$http->get('/busy', static function () use ($pool): Response {
    return Response::text('conn ' . $pool->with(static function (Conn $conn): int {
        sleep(0.05);
        for ($until = hrtime(true) + 60_000_000; hrtime(true) < $until;) {
        }
        return $conn->n;
    }));
});

return $app;

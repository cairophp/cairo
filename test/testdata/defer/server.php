<?php

// Requests whose deferred calls run while they are stopped at their
// deadline, in ways that go wrong (test/defer_test.go). What ran is in the
// server's log.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Middleware;

use function Cairo\defer;
use function Cairo\sleep;

// Outside every function there is no request yet: what is deferred here
// has no end to run at.
try {
    defer(error_log(...), 'server.php: ran');
    error_log('server.php: taken');
} catch (LogicException $e) {
    error_log('server.php: refused');
}

$app = new App();
$app->concurrency(getenv('CAIRO_MODE') ?: 'fibers');
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->use(Middleware::timeout(0.3));

/** Goes on until it is stopped, whatever is thrown. */
function spin(): never
{
    while (true) {
        try {
            for ($i = 0;; $i++);
        } catch (Throwable) {
        }
    }
}

// A deferred call that throws, one that never ends, one that exits: the
// others run, and the request's thread serves on.
$http->get('/stopped', function (Request $req): Response {
    defer(error_log(...), 'last to run');
    defer(match ($req->query('by')) {
        'exception' => fn () => throw new RuntimeException('no rollback'),
        'loop' => fn () => spin(),
        'exit' => fn () => exit(1),
        'wait' => fn () => sleep(1.0),
        default => fn () => null,
    });
    defer(error_log(...), 'first to run');
    spin();
});

// Functions on the stack each have their own.
$http->get('/deep', function (): Response {
    $down = function (int $n) use (&$down): void {
        defer(error_log(...), "level $n");
        $n === 0 ? spin() : $down($n - 1);
    };
    $down(3);
    return Response::text('never');
});

$http->get('/exit', function (): Response {
    defer(error_log(...), 'after exit()');
    exit(0);
});

$http->get('/', fn (): Response => Response::text('ok'));

return $app;

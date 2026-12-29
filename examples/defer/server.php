<?php

// defer(), as Go has it: what a function opened is closed when the function
// ends, by a return, by an exception, and also where the request is stopped
// at its deadline, where PHP runs no finally block. The call that cleans up
// stands next to the one that made it necessary.
//
//     cairo run examples/defer/server.php
//     curl 'localhost:8080/report?rows=3'
//     curl -i 'localhost:8080/report?rows=0'
//     curl -i localhost:8080/spin
//     curl localhost:8080/state

declare(strict_types=1);

use Cairo\Config;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Middleware;
use Cairo\Sync\Mutex;

use function Cairo\defer;
use function Cairo\sleep;

if (($mode = getenv('CAIRO_MODE')) !== false && $mode !== '') {
    Config::concurrency($mode);
}
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');
$http->use(Middleware::timeout((float) (getenv('CAIRO_TIMEOUT') ?: 30)));

/** The one report file of this thread, and who has it open. */
final class Report
{
    public static ?Mutex $lock = null;
    public static int $open = 0;
    /** @var list<string> what the last request cleaned up, in the order it did */
    public static array $cleaned = [];

    public static function clean(string $what): void
    {
        self::$cleaned[] = $what;
    }
}

/** Writes $rows rows, one request at a time, and returns the size. */
function writeReport(int $rows): int
{
    $lock = Report::$lock ??= new Mutex();
    $lock->lock();
    defer($lock->unlock(...));

    Report::$open++;
    Report::$cleaned = [];
    $file = tmpfile();
    defer(function () use ($file): void {
        fclose($file);
        Report::$open--;
        Report::clean('file closed');
    });

    if ($rows < 1) {
        throw new InvalidArgumentException('a report has a row at least');
    }
    for ($i = 1; $i <= $rows; $i++) {
        // One for each row, and all of them when the function ends: the
        // last one first, before the file is closed.
        defer(Report::clean(...), "row $i");
        fwrite($file, "row $i\n");
    }
    sleep(0.01);   // a query: another request waits for the lock meanwhile
    return (int) ftell($file);
}

$http->get('/report', function (Request $req): Response {
    try {
        return Response::json(['bytes' => writeReport((int) ($req->query('rows') ?? '3')), 'cleaned' => Report::$cleaned]);
    } catch (InvalidArgumentException $e) {
        return Response::json(['error' => $e->getMessage(), 'cleaned' => Report::$cleaned], 422);
    }
});

$http->get('/state', fn (): Response => Response::json(['open' => Report::$open, 'free' => (Report::$lock ??= new Mutex())->with(fn (): bool => true)]));

// A loop that never waits and that no exception ends: the request is stopped
// at its deadline, and what its functions deferred runs all the same.
$http->get('/spin', function (): Response {
    defer(error_log(...), 'spin: closed');
    // The deadline has passed by now, so a wait of the request's own ends
    // at once: a rollback runs under a context that the deadline leaves alone.
    defer(fn () => Context::current()->withoutCancel(5)->run(function (): void {
        sleep(0.05);
        error_log('spin: rolled back');
    }));
    while (true) {
        try {
            for ($i = 0;; $i++);
        } catch (Throwable) {
            // Code that goes on after the deadline's exception is stopped for good.
        }
    }
});

// A deferred call may wait: only its request waits with it.
$http->get('/wait', function (Request $req): Response {
    $slow = function () use ($req): string {
        defer(sleep(...), (float) ($req->query('s') ?? '1'));
        return 'waited';
    };
    return Response::text($slow());
});

$http->serve();

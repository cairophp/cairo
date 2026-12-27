<?php

// The app of test/clock_set_test.go. Its PHP reads a time of day that the
// app sets itself (clock.c, loaded before the C library), and Go reads the
// system's: what the two see when the system's clock is set while requests
// are in flight.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Middleware;
use Cairo\Pool;

use function Cairo\sleep;

/** Sets the time of day that PHP reads in this process $seconds ahead of the system's. */
function cairo_test_set_clock(float $seconds): void
{
    $file = fopen((string) getenv('CAIRO_TEST_CLOCK'), 'r+b');
    fwrite($file, pack('q', (int) ($seconds * 1e9)));
    fclose($file);
}

/** What a wait on the thread and an operation in Go make of the context that is current. */
function cairo_test_waits(): string
{
    try {
        sleep(0.02);
        $conn = @stream_socket_client('tcp://' . getenv('CAIRO_HTTP'), $errno, $error, 2.0);
        if ($conn === false) {
            return "no connection: $error";
        }
        fclose($conn);
        return 'ok';
    } catch (Throwable $e) {
        return $e::class . ': ' . $e->getMessage();
    }
}

$app = new App();
$app->detectBlocking(0.2);
$http = $app->http((string) getenv('CAIRO_HTTP'))
    ->use(Middleware::timeout(30.0));

// The time of day that PHP reads, which ?ahead sets first.
$http->get('/clock', function (Request $req): Response {
    if ($req->query('ahead') !== null) {
        cairo_test_set_clock((float) $req->query('ahead'));
    }
    return Response::json(['now' => microtime(true)]);
});

// What a request has left of the server's thirty seconds, and a context of
// five seconds under it, with a wait and an operation in Go under each.
// ?set sets the clock once both contexts are made.
$http->get('/left', function (Request $req, Context $ctx): Response {
    $five = $ctx->withTimeout(5.0);
    if ($req->query('set') !== null) {
        cairo_test_set_clock((float) $req->query('set'));
    }
    return Response::json([
        'request' => cairo_test_waits(),
        'left' => $ctx->remaining(),
        'five' => $five->run(cairo_test_waits(...)),
        'five_left' => $five->remaining(),
        'ends_in' => (float) $ctx->deadline()?->format('U.u') - microtime(true),
    ]);
});

// PHP code that keeps its thread for ?for seconds, where no fiber is made
// to give way: what the blocking detector reports past its fifth of a second.
$http->get('/keep', function (Request $req): Response {
    $list = [2, 1];
    usort($list, static function (int $a, int $b) use ($req): int {
        $end = hrtime(true) + (int) ((float) $req->query('for') * 1e9);
        while (hrtime(true) < $end) {
        }
        return $a <=> $b;
    });
    return Response::text('kept');
});

// A pool retires a connection that was idle for 0.2 s. The clock is set
// back while the first one is idle, and forward while the second is.
$http->get('/pool', function (): Response {
    $opened = 0;
    $pool = new Pool(function () use (&$opened): int {
        return ++$opened;
    }, maxIdleTime: 0.2);
    $taken = [];
    foreach ([[-35.0, 0.3], [0.0, 0.0]] as [$ahead, $wait]) {
        $taken[] = $pool->with(fn (int $connection): int => $connection);
        cairo_test_set_clock($ahead);
        sleep($wait);
    }
    $taken[] = $pool->with(fn (int $connection): int => $connection);
    return Response::json($taken);
});

return $app;

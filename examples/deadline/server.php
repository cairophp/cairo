<?php

// Hard deadlines: Middleware::timeout() gives every request a deadline, and
// past it PHP code is stopped where it runs, even in a loop that never waits
// on I/O. The request gets 504 and the PHP thread is free again.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Middleware;

use function Cairo\async;
use function Cairo\await;

/** What the stopped requests saw, read back through /stats. */
final class Seen
{
    /** @var array<string, mixed> */
    public static array $log = [];
}

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080')
    ->use(Middleware::timeout((float) (getenv('CAIRO_TIMEOUT') ?: 0.5)));

// A CPU loop that never suspends its fiber.
$http->get('/spin', function (): Response {
    $i = 0;
    try {
        while (true) {
            $i++;
        }
    } finally {
        Seen::$log['spin'] = $i > 0;
    }
});

// A loop that catches everything and carries on: still stopped. The second
// stop unwinds like exit(): catch and finally blocks are skipped.
$http->get('/spin-catch', function (): Response {
    $caught = 0;
    while (true) {
        try {
            for ($i = 0; $i < 1_000_000_000; $i++) {
            }
        } catch (\Throwable $e) {
            Seen::$log['spin_catch'] = ++$caught;
            Seen::$log['caught'] = get_class($e);
        }
    }
});

// The loop runs in an async() task; the request waits for it.
$http->get('/spin-async', function (Request $req, Context $ctx): Response {
    $task = async(function (): int {
        $n = 0;
        while (true) {
            $n = ($n + 1) % 1000;
        }
    });
    try {
        return Response::text((string) await($task));
    } catch (Context\DeadlineExceeded $e) {
        Seen::$log['async'] = get_class($e);
        throw $e;
    }
});

// An answer that comes after the deadline has nobody to go to: the client
// has its 504, and Cairo drops the answer, however large.
$http->get('/late', function (): Response {
    try {
        while (true) {
        }
    } catch (Context\DeadlineExceeded) {
        // Stopped by Cairo, so the request has ended on its side.
    }
    return Response::text(str_repeat('late ', 200_000));
});

// A client that leaves before the deadline ends the request's context as
// canceled. The loop is stopped at the deadline all the same (it gives up
// by itself after ?for= seconds).
$http->get('/spin-left', function (Request $req): Response {
    $end = microtime(true) + (float) $req->query('for');
    try {
        while (microtime(true) < $end) {
        }
        Seen::$log['left'] = 'ran to its end';
    } catch (\Throwable $e) {
        Seen::$log['left'] = get_class($e);
        throw $e;
    }
    return Response::text("done\n");
});

// Code in a fiber that the app made itself is stopped as the handler that
// resumed it would be: ?in= a loop, a loop that catches everything, a
// sleep() or a read from ?peer=, which never writes.
$http->get('/fiber', function (Request $req): Response {
    $in = (string) $req->query('in');
    $peer = (string) $req->query('peer');
    $fiber = new \Fiber(static function () use ($in, $peer): void {
        $end = microtime(true) + 4;
        try {
            match ($in) {
                'sleep' => sleep(4),
                'read' => fread(stream_socket_client('tcp://' . $peer), 1),
                default => null,
            };
            while ($in === 'loop' && microtime(true) < $end) {
            }
            while ($in === 'catch' && microtime(true) < $end) {
                try {
                    for ($i = 0; $i < 1_000_000_000; $i++) {
                    }
                } catch (\Throwable $e) {
                    Seen::$log['fiber_catch'] = get_class($e);
                }
            }
        } catch (\Throwable $e) {
            Seen::$log['fiber_' . $in] = get_class($e);
            throw $e;
        }
    });
    $fiber->start();
    return Response::text("the fiber ran to its end\n");
});

// Cleanup on the way out has its time, however the code learned of the
// deadline: ?in=wait in a sleep that throws at the deadline, ?in=spin in a
// loop that is stopped there. The cleanup takes ?ms= of calls, and what goes
// on for longer is unwound.
$http->get('/cleanup', function (Request $req): Response {
    $in = (string) $req->query('in');
    $ms = (float) $req->query('ms');
    try {
        if ($in === 'wait') {
            \Cairo\sleep(4);
        }
        while (true) {
        }
    } catch (Context\DeadlineExceeded $e) {
        $caught = hrtime(true);
        $key = "cleanup_{$in}_" . (int) $ms;
        try {
            while (($for = (hrtime(true) - $caught) / 1e6) < $ms) {
                Seen::$log[$key] = round($for);   // how far it came, should it be unwound
            }
            Seen::$log[$key] = 'done';
        } catch (\Throwable $again) {
            Seen::$log[$key] = get_class($again) . ' during the cleanup';
        }
        throw $e;
    }
});

// The deadline stops code between any two opcodes, and so before the one that
// stores the next part of an interpolated string (?at=part: the loop's jump
// lands on it) or the next argument of a call (?at=argument: the jump that
// `??` takes does). The route goes on after Context\DeadlineExceeded, so that
// the unwind lands there as well.
$http->get('/between', function (Request $req): Response {
    $at = (string) $req->query('at');
    $given = $req->query('given');
    $length = static fn (string $s): int => strlen($s);
    $n = 1000;
    while (true) {
        try {
            if ($at === 'part') {
                while (true) {
                    $s = "{$n} of {$at}";
                    $n++;
                }
            }
            while (true) {
                // The argument of the first call leaves its pointer where the
                // second call's goes.
                $n += $length(str_repeat('b', 50) . $n);
                $n += $length($given ?? 'none');
            }
        } catch (Context\DeadlineExceeded $e) {
            Seen::$log["between_{$at}"] = (Seen::$log["between_{$at}"] ?? 0) + 1;
        }
    }
});

// Fast requests are not touched.
$http->get('/ok', fn (): Response => Response::text("ok\n"));

$http->get('/stats', fn (): Response => Response::json(Seen::$log));

return $app;

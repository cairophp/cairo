<?php

// For test/switch_fault_test.go: a fatal error at the fiber switch of a
// request that waits (probe.fail_switch, in the tests' binary only), where
// its fiber goes to sleep (/fail/asleep) or where it wakes (/fail/awake).
// The thread's PHP ends with it, and a shutdown function of the app still
// runs, on the thread's own stack: it closes the socket that another request
// waits on, which asks the thread who waits there, and notes what it found.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;
use Cairo\Native;
use Cairo\RequestLocal;

final class Seen
{
    public static int $requests = 0;
}

// A request-local static: what moves at each fiber switch.
RequestLocal::register(Seen::class, 'requests');

/** The request that waits beside the one that fails, for all of its thread. */
final class Beside
{
    public static int $waiting = 0;

    /** @var resource|null the socket it waits on */
    public static $socket = null;
}

/** Where the fatal error left the fiber of the request that asked for it. */
function left(Fiber $fiber): string
{
    return match (true) {
        $fiber->isSuspended() => 'suspended',
        $fiber->isTerminated() => 'ended',
        default => 'running',
    };
}

/** As the thread's PHP shuts down: closes that socket and notes how it went. */
function close_late(): void
{
    $mine = Fiber::getCurrent();
    register_shutdown_function(static function () use ($mine): void {
        $in = Fiber::getCurrent() === null ? 'no fiber' : 'a fiber';
        try {
            $did = 'closed ' . var_export(fclose(Beside::$socket), true);
        } catch (Throwable $e) {
            $did = get_class($e) . ': ' . $e->getMessage();
        }
        $note = "in $in\nthe request's fiber " . left($mine) . "\n$did\ndone\n";
        file_put_contents((string) getenv('NOTE_FILE'), $note);
    });
}

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ok', static fn (): Response => Response::text("ok\n"));

$http->get('/waiting', static fn (): Response => Response::text((string) Beside::$waiting));

// Reads from a server that takes connections and never answers (QUIET).
$http->get('/wait', static function (): Response {
    Beside::$socket = stream_socket_client('tcp://' . getenv('QUIET'));
    Beside::$waiting++;
    return Response::text('read ' . var_export(fread(Beside::$socket, 1), true));
});

// The next switch of the thread is this fiber's, out of it as it sleeps.
$http->get('/fail/asleep', static function (): Response {
    close_late();
    Native::call('probe.fail_switch');
    Cairo\sleep(0.01);
    return Response::text("awake\n");
});

// The one after is the switch back into it, 10 ms later.
$http->get('/fail/awake', static function (): Response {
    close_late();
    Native::call('probe.fail_switch', ['after' => 1]);
    Cairo\sleep(0.01);
    return Response::text("awake\n");
});

return $app;

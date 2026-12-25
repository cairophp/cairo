<?php

// For test/fatal_shutdown_test.go: a fatal error that ends a wait itself.
// A request registers a shutdown function, has the next wait of its thread
// end in a fatal error (probe.fail_park, where the wait begins) and enters a
// wait (/fail/...). PHP frees the stack of that fiber at once and runs the
// shutdown function, which meets what the wait had noted on the thread. Some
// of it is asked about only by code that runs in a fiber: that code runs in
// one that was started before the wait, so its stack is another.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Native;

/** How many requests are in their wait: each counts just before it. */
final class Waiting
{
    public static int $requests = 0;
}

/**
 * The server that ?addr names, which takes connections and never answers.
 *
 * @return array{string, int}
 */
function server_of(Request $req): array
{
    [$ip, $port] = explode(':', (string) $req->query('addr'));
    return [$ip, (int) $port];
}

/** @return resource a connection to that server */
function connection_to(Request $req)
{
    [$ip, $port] = server_of($req);
    return stream_socket_client("tcp://$ip:$port");
}

/**
 * Runs $late as the PHP request shuts down and notes what came of it.
 *
 * @param Closure(): string $late
 */
function late(Closure $late): void
{
    register_shutdown_function(static function () use ($late): void {
        try {
            $did = $late();
        } catch (Throwable $e) {
            $did = get_class($e) . ': ' . $e->getMessage();
        }
        file_put_contents((string) getenv('NOTE_FILE'), $did . "\ndone\n");
    });
}

/**
 * As late(), with $late run in a fiber that is started here.
 *
 * @param Closure(): string $late
 */
function late_in_fiber(Closure $late): void
{
    $fiber = new Fiber(static function () use ($late): string {
        Fiber::suspend();
        return $late();
    });
    $fiber->start();
    late(static function () use ($fiber): string {
        $fiber->resume();
        return $fiber->getReturn();
    });
}

/** The next wait that begins on this thread ends in a fatal error. */
function fail_next_wait(): void
{
    Native::call('probe.fail_park');
}

$app = new App();
if (extension_loaded('waits')) {
    $app->nonBlocking(['waits'], concurrent: true);
}
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ok', static fn (): Response => Response::text("ok\n"));

$http->get('/waiting', static fn (): Response => Response::text((string) Waiting::$requests));

// A request that waits on a socket all along, beside the one that fails.
$http->get('/wait', static function (Request $req): Response {
    $stream = connection_to($req);
    Waiting::$requests++;
    return Response::text('read ' . var_export(fread($stream, 1), true));
});

// A read of a persistent stream, which is busy meanwhile; the shutdown
// function writes to the stream.
$http->get('/fail/stream', static function (Request $req): Response {
    $stream = pfsockopen(...server_of($req));
    late(static fn (): string => 'wrote ' . var_export(fwrite($stream, "late\n"), true));
    fail_next_wait();
    return Response::text('read ' . var_export(fread($stream, 1), true));
});

// A read of a socket; the shutdown function closes another in a fiber,
// which asks who waits on it.
$http->get('/fail/socket', static function (Request $req): Response {
    $stream = connection_to($req);
    $other = connection_to($req);
    late_in_fiber(static fn (): string => 'closed ' . var_export(fclose($other), true));
    fail_next_wait();
    return Response::text('read ' . var_export(fread($stream, 1), true));
});

// The connect of a persistent connection, to a server that never greets;
// the shutdown function makes another persistent connection.
$http->get('/fail/connect', static function (Request $req): Response {
    [$ip, $port] = server_of($req);
    late(static function (): string {
        $pdo = new PDO('sqlite::memory:', null, null, [PDO::ATTR_PERSISTENT => true]);
        return 'sqlite gave ' . var_export($pdo->query('SELECT 41 + 1')->fetchColumn(), true);
    });
    fail_next_wait();
    new PDO("mysql:host=$ip;port=$port;dbname=app", 'app', 'app', [PDO::ATTR_PERSISTENT => true]);
    return Response::text('connected');
});

// The free handler of an object of the waits extension, which says goodbye
// to its server and waits for the answer; the shutdown function reads a
// file in a fiber, where each call asks whether its fiber frees an object.
$http->get('/fail/free', static function (Request $req): Response {
    $connection = new WaitsFarewell(...server_of($req));
    late_in_fiber(
        static fn (): string => 'read ' . strlen((string) file_get_contents(__FILE__, false, null, 0, 5))
    );
    fail_next_wait();
    unset($connection);
    return Response::text('left');
});

// A wait of the waits extension on its connection, as a library waits; the
// shutdown function closes another socket while a request still waits on
// one, which asks whether a library waits on it.
$http->get('/fail/library', static function (Request $req): Response {
    $stream = connection_to($req);
    $other = connection_to($req);
    late(static fn (): string => 'closed ' . var_export(fclose($other), true));
    fail_next_wait();
    return Response::text('polled ' . waits_poll($stream, 10000));
});

return $app;

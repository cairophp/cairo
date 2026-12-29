<?php

// Native functions in Rust: a library that is linked into the cairo
// binary and called from PHP as functions. What src/lib.rs registers as
// monitor.check is the PHP function Native\Monitor\check(), and the
// fields of its argument in Rust are its parameters. This app is a status
// page: monitor.uptime and monitor.summary only compute, so they are
// quick functions and run on the PHP thread that calls them, and
// monitor.check connects to a service, so it runs beside the thread while
// its fiber is suspended, and the thread serves the other requests.
// `cairo funcs` lists what a binary has, and `cairo funcs --stubs DIR`
// writes the functions as stubs for an IDE.
//
// MONITOR_SERVICES names what is checked: "db=10.0.0.5:5432,cache=10.0.0.6:6379".
//
// The other direction: with MONITOR_WATCH_MS set (30000 is every half
// minute), src/watch.rs checks the services beside the requests, from the
// server's start to its stop, and calls the two handlers that this file
// declares with handle(): one tells it what to watch, and one is
// told when a service goes down or comes back.
//
// A route that Rust answers by itself, with no PHP thread: /badge/{up}/{total}
// is src/badge.rs, which src/lib.rs registers as `route "monitor.badge"`,
// and this file names it with new RustRoute('monitor.badge'). The class
// says which language answers. Nothing of this file runs for it: the
// function checks its own input.

declare(strict_types=1);

use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\RustRoute;
use Cairo\Http\Server;
use Cairo\Middleware;
use Cairo\NativeException;

use function Cairo\async;
use function Cairo\await;
use function Cairo\handle;
use function Native\Monitor\check;
use function Native\Monitor\summary;
use function Native\Monitor\uptime;

/**
 * The services of MONITOR_SERVICES. An address comes from here alone,
 * never from a request.
 *
 * @return array<string, array{host: string, port: int}>
 */
function services(): array
{
    $out = [];
    foreach (array_filter(explode(',', (string) getenv('MONITOR_SERVICES'))) as $entry) {
        if (preg_match('/^([a-z][a-z0-9_-]{0,31})=([0-9a-f.:]+):([0-9]{1,5})$/D', trim($entry), $m) === 1) {
            $out[$m[1]] = ['host' => $m[2], 'port' => (int) $m[3]];
        }
    }
    return $out;
}

$services = services();

// What the watcher in Rust calls. Each runs as a request does, in a fiber
// of a PHP thread, so it can use whatever the app's PHP uses.
handle('monitor.services', function () use ($services): array {
    $list = [];
    foreach ($services as $name => $service) {
        $list[] = ['name' => $name] + $service;
    }
    return $list;
});
handle('monitor.changed', function (array $change) use ($services): void {
    if (isset($services[$change['service'] ?? ''])) {
        // Where a real app sends a mail or a message.
        error_log(sprintf('monitor: %s is %s', $change['service'], ($change['up'] ?? false) === true ? 'up' : 'down'));
    }
});

$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');
$http->use(Middleware::timeout((float) (getenv('CAIRO_TIMEOUT') ?: 5)));

// /status checks every service at once: each check waits in Rust while
// its fiber is suspended, so all of them take as long as the slowest.
$http->get('/status', function () use ($services): Response {
    $tasks = [];
    foreach ($services as $name => $service) {
        $tasks[$name] = async(fn (): array => check($service['host'], $service['port'], timeout_ms: 1000));
    }
    $checks = array_map(fn ($task): array => await($task), $tasks);
    if ($checks === []) {
        return Response::json(['services' => [], 'uptime' => null]);
    }
    $up = count(array_filter($checks, fn (array $check): bool => $check['up']));
    return Response::json([
        'services' => array_map(fn (array $check): bool => $check['up'], $checks),
        'uptime' => round(uptime(up: $up, total: count($checks)), 1),
        'median_ms' => round(summary(ms: array_column($checks, 'ms'))['median'], 1),
    ]);
});

// /check?service=db is one service, by its name.
$http->get('/check', function (Request $req) use ($services): Response {
    $service = $services[$req->query('service') ?? ''] ?? null;
    if ($service === null) {
        return Response::json(['error' => 'unknown_service'], 404);
    }
    return Response::json(['up' => check($service['host'], $service['port'])['up']]);
});

// /uptime?up=998&total=1000
$http->get('/uptime', function (Request $req): Response {
    try {
        $percent = uptime(up: (int) $req->query('up'), total: (int) $req->query('total'));
    } catch (NativeException $e) {
        // The kind is the function's own: cairo::Error::new("invalid", ...) in Rust.
        return Response::json(['error' => $e->kind], 422);
    }
    return Response::json(['uptime' => round($percent, 2)]);
});

// Answered in Rust, with no PHP: an SVG of the uptime for a README.
$http->get('/badge/{up}/{total}', new RustRoute('monitor.badge'));

$http->serve();

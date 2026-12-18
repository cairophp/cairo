<?php

// For test/handlers_test.go and test/native_rust_calls_test.go: handlers
// that the tests' Go code (test/probe/calls.go) and Rust code
// (test/testdata/rustfuncs/src/calls.rs) call, and routes that have them
// call.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Native;
use Cairo\NativeException;

use function Cairo\{async, await, sleep};

/** What the handlers saw, read back through /seen. */
final class Seen
{
    /** @var array<string, mixed> */
    public static array $log = [];
}

$app = (new App())->concurrency(getenv('CAIRO_MODE') ?: 'fibers');
if (($places = (int) getenv('CAIRO_IN_FLIGHT')) > 0) {
    $app->maxInFlight($places);
}
if (getenv('CAIRO_SLOW') !== false) {
    $app->slowRequests(0.05);
}

$app->handle('probe.echo', fn (array $args, Context $ctx): array => ['args' => $args, 'deadline' => $ctx->deadline() !== null]);
$app->handle('probe.slow', function (array $args): array {
    sleep((float) $args['s']);
    return ['slept' => $args['i']];
});
$app->handle('probe.throws', fn () => throw new RuntimeException('the handler said no'));
$app->handle('probe.kind', fn () => throw new NativeException('not_found', 'no such order'));
$app->handle('probe.resource', fn () => fopen('php://memory', 'r'));
$app->handle('probe.nothing', fn () => null);
$app->handle('probe.note', function (array $args): int {
    Seen::$log['notes'][] = $args['from'] ?? '?';
    return count(Seen::$log['notes']);
});
// Calls a native function itself.
$app->handle('probe.calls', fn (array $args): mixed => Native::call($args['fn'], $args['with'] ?? []));
// The same from a task under withoutCancel(), which its request's end does not end.
$app->handle('probe.calls_detached', fn (array $args, Context $ctx): mixed => $ctx->withoutCancel(5.0)->run(
    static fn (): mixed => await(async(static fn (): mixed => Native::call($args['fn'], $args['with'] ?? []))),
));
// Ends with its caller's context, and says how.
$app->handle('probe.long', function (array $args, Context $ctx): string {
    try {
        sleep(30.0);
    } catch (Context\ContextException $e) {
        // A file: in classic mode a static is gone with the request.
        file_put_contents((string) getenv('CAIRO_SEEN'), get_class($e));
        throw $e;
    }
    return 'slept through';
});

$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

/** What a native function answered, or how it failed. */
$native = function (string $name, Request $req): Response {
    try {
        return Response::json(['result' => Native::call($name, json_decode($req->query('q') ?? '{}', true))]);
    } catch (NativeException $e) {
        return Response::json(['kind' => $e->kind, 'error' => $e->getMessage()]);
    }
};
foreach (['kick', 'kicked', 'callback', 'quickback'] as $name) {
    $http->get("/$name", fn (Request $req): Response => $native("probe.$name", $req));
}
// The same from inside a function in Rust, and under a context that PHP
// ends while the handler runs.
$http->get('/rcallback', fn (Request $req): Response => $native('rprobe.callback', $req));
$http->get('/rdeadline', function (): Response {
    try {
        Context::current()->withTimeout(0.1)->run(fn () => Native::call('rprobe.callback', ['handler' => 'probe.long']));
    } catch (Context\ContextException $e) {
        return Response::text(get_class($e));
    }
    return Response::text('the call returned');
});
$http->get('/seen', function (): Response {
    $long = (string) getenv('CAIRO_SEEN');
    return Response::json(Seen::$log + (is_file($long) ? ['long' => file_get_contents($long)] : []));
});

return $app;

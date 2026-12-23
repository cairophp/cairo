<?php

// For test/native_test.go: the checks of checks.php in each concurrency
// mode (CAIRO_MODE), in an offload job and in a world, and native functions
// under the contexts of PHP.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Response;
use Cairo\Middleware;
use Cairo\Native;
use Cairo\World;

use function Cairo\async;
use function Cairo\await;
use function Cairo\offload;
use function Cairo\sleep;

require_once __DIR__ . '/checks.php';

/** What a request saw after its answer was decided, read back through /seen. */
final class Seen
{
    /** @var array<string, mixed> */
    public static array $log = [];
}

$mode = getenv('CAIRO_MODE') ?: 'fibers';
$app = (new App())->concurrency($mode);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
if (($timeout = (float) getenv('CAIRO_TIMEOUT')) > 0) {
    $http->use(Middleware::timeout($timeout));
}

$http->get('/checks', fn (): Response => Response::json(native_checks()));
$http->get('/offload', fn (): Response => Response::json(offload('native_checks')));
$http->get('/world', fn (): Response => Response::json((new World())->run('native_checks')));
if ($mode === 'classic') {
    $http->scripts(__DIR__ . '/site');
}

// A context of PHP ends the call in Go: its own deadline, and cancel().
$http->get('/contexts', function (): Response {
    $out = [];
    $start = microtime(true);
    try {
        Context::current()->withTimeout(0.1)->run(fn () => Native::call('probe.wait', ['ms' => 10_000]));
    } catch (Context\ContextException $e) {
        $out['timeout'] = get_class($e);
    }
    $ctx = Context::current()->withCancel();
    $task = async(fn () => $ctx->run(fn () => Native::call('probe.wait', ['ms' => 10_000])));
    sleep(0.05);
    $ctx->cancel();
    try {
        await($task);
    } catch (Context\ContextException $e) {
        $out['cancel'] = get_class($e);
    }
    $out['seconds'] = round(microtime(true) - $start, 1);
    $out['after'] = Native::call('probe.wait', ['ms' => 1]);
    return Response::json($out);
});

// A request whose client left: a call that waits fails with the context's
// exception, a quick one still runs, and so does one that waits under
// withoutCancel(), for cleanup on the way out.
$http->get('/left', function (): Response {
    try {
        return Response::text(Native::call('probe.wait', ['ms' => 30_000]));
    } catch (Context\Canceled $e) {
        Seen::$log = [
            'ended' => native_thrown('probe.wait', ['ms' => 1]),
            'quick' => native_thrown('probe.fail', ['how' => 'fine']),
            'cleanup' => Context::current()->withoutCancel(2.0)->run(fn () => native_thrown('probe.wait', ['ms' => 20])),
        ];
        throw $e;
    }
});

// A function that does not look at its context, past the request's deadline.
$http->get('/stubborn', fn (): Response => Response::text(Native::call('probe.stubborn', ['ms' => 2000])));
$http->get('/quick', fn (): Response => Response::text(Native::call('probe.fail', ['how' => 'fine'])));

// A result that the thread's memory_limit has no room for.
$http->get('/big', function (): Response {
    $waiting = async(fn () => Native::call('probe.wait', ['ms' => 300]));
    $got = native_thrown('probe.big_later', ['bytes' => 24 << 20]);
    return Response::json(['big' => substr($got, 0, 200), 'beside' => await($waiting)]);
});

$http->get('/seen', fn (): Response => Response::json(Seen::$log));

return $app;

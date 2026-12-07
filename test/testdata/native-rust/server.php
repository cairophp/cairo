<?php

// For test/native_rust_test.go: the checks of checks.php in each
// concurrency mode (CAIRO_MODE), in an offload job and in a world, and
// Rust functions that wait under the contexts of PHP.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Middleware;
use Cairo\World;

use function Cairo\async;
use function Cairo\await;
use function Cairo\offload;
use function Cairo\sleep;
use function Native\Rprobe\context;
use function Native\Rprobe\fail;
use function Native\Rprobe\stubborn;
use function Native\Rprobe\wait;

require_once __DIR__ . '/checks.php';

$mode = getenv('CAIRO_MODE') ?: 'fibers';
$app = (new App())->concurrency($mode);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
if (($timeout = (float) getenv('CAIRO_TIMEOUT')) > 0) {
    $http->use(Middleware::timeout($timeout));
}

$http->get('/checks', fn (): Response => Response::json(rust_checks()));
$http->get('/offload', fn (): Response => Response::json(offload('rust_checks')));
$http->get('/world', fn (): Response => Response::json((new World())->run('rust_checks')));
if ($mode === 'classic') {
    $http->scripts(__DIR__ . '/site');
}

// /wait?ms=1000 waits in Rust.
$http->get('/wait', fn (Request $req): Response => Response::text(wait((int) $req->query('ms'))));

// What a function sees of the context of its call: the request's
// deadline, and that of a context PHP made, which ends it sooner.
$http->get('/contexts', function (): Response {
    $out = ['request' => context()];
    $out['shorter'] = Context::current()->withTimeout(0.5)->run(fn (): array => context());
    $start = microtime(true);
    try {
        Context::current()->withTimeout(0.1)->run(fn () => wait(10_000));
    } catch (Context\ContextException $e) {
        $out['timeout'] = get_class($e);
    }
    $ctx = Context::current()->withCancel();
    $task = async(fn () => $ctx->run(fn () => wait(10_000)));
    sleep(0.05);
    $ctx->cancel();
    try {
        await($task);
    } catch (Context\ContextException $e) {
        $out['cancel'] = get_class($e);
    }
    $out['seconds'] = round(microtime(true) - $start, 1);
    $out['after'] = wait(1);
    return Response::json($out);
});

// A function that does not look at its context, past the request's deadline.
$http->get('/stubborn', fn (): Response => Response::text(stubborn(2000)));
$http->get('/quick', fn (): Response => Response::text(fail('fine')));

// A result that the thread's memory_limit has no room for.
$http->get('/big', function (): Response {
    $waiting = async(fn () => wait(300));
    $got = rust_thrown('Native\Rprobe\big_later', 24 << 20);
    return Response::json(['big' => substr($got, 0, 200), 'beside' => await($waiting)]);
});

return $app;

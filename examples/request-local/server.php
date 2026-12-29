<?php

// Request-local statics: Tenant::$current holds a separate value for each
// request, though many requests run on one PHP thread at once.
//
//     cairo run server.php
//     curl 'localhost:8080/tenant?name=acme'
//     curl 'localhost:8080/locale?set=fr_FR'

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\RequestLocal;

use function Cairo\{async, await, offload, sleep};

final class Tenant
{
    public static string $current = 'none';
    /** @var list<string> */
    private static array $seen = [];
    /** @var list<string> */
    public static array $features = ['search', 'billing'];

    /** @var list<string> the thread's own: what the tasks of /late read */
    public static array $late = [];

    /** @return list<string> */
    public static function seen(string $name): array
    {
        self::$seen[] = $name;
        return self::$seen;
    }
}

/**
 * For offload(): what the job started with, after which it sets TENANT and
 * unsets BOOTED on its offload thread.
 *
 * @return array{tenant: string|false, booted: string|false}
 */
function tenant_job(string $name): array
{
    $before = ['tenant' => getenv('TENANT'), 'booted' => getenv('BOOTED')];
    putenv('TENANT=' . $name);
    putenv('BOOTED');
    return $before;
}

Tenant::$current = 'boot';   // what each request starts with
sort(Tenant::$features);     // passed by reference: still each request's own
RequestLocal::register(Tenant::class, 'current', 'seen', 'features');

// putenv() is request-local too: each request starts from what server.php
// set, and what a request sets ends with it.
putenv('BOOTED=yes');

// So is PHP's default locale (ext/intl) where requests run side by side:
// a framework sets it for each request, and PHP's formatters read it.
if (class_exists(Locale::class)) {
    Locale::setDefault('de_DE');
}

Config::concurrency(getenv('CAIRO_MODE') ?: 'fibers');
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

// Sets the tenant, waits while other requests run on the thread, then
// reads it back from an async() task: always its own.
$http->get('/tenant', function (Request $req): Response {
    $before = Tenant::$current;
    $name = (string) $req->query('name');
    Tenant::$current = $name;
    $seen = Tenant::seen($name);
    sleep(0.2);
    $after = await(async(fn (): string => Tenant::$current));
    return Response::json(['before' => $before, 'after' => $after, 'seen' => $seen]);
});

// Sets TENANT and unsets BOOTED for this request, waits while others run,
// and reads both back from an async() task.
$http->get('/env', function (Request $req): Response {
    $before = ['tenant' => getenv('TENANT'), 'booted' => getenv('BOOTED')];
    putenv('TENANT=' . $req->query('name'));
    putenv('BOOTED');
    sleep(0.2);
    $after = await(async(fn (): array => ['tenant' => getenv('TENANT'), 'booted' => getenv('BOOTED')]));
    return Response::json(['before' => $before, 'after' => $after, 'listed' => getenv()['TENANT'] ?? null]);
});

// Sets the default locale for this request, waits while others run, and
// reads it back from an async() task, as PHP code sees it and as PHP's own
// formatters do.
$http->get('/locale', function (Request $req): Response {
    if (!class_exists(Locale::class)) {
        return new Response(501, [], 'this PHP has no ext/intl');
    }
    $before = Locale::getDefault();
    if ($req->query('set') !== null) {
        Locale::setDefault((string) $req->query('set'));
    }
    sleep(0.2);
    $after = await(async(fn (): array => [
        'default' => Locale::getDefault(),
        'formatter' => (new NumberFormatter('', NumberFormatter::DECIMAL))->getLocale(Locale::VALID_LOCALE),
    ]));
    return Response::json(['before' => $before, 'after' => $after]);
});

// The same in a job on an offload thread, whose next job is another
// request's: it starts from what server.php set there.
$http->get('/env/offloaded', fn (Request $req): Response => Response::json(offload('tenant_job', (string) $req->query('name'))));

// Adds a feature to the tenant's list, waits while other requests run, and
// answers the list: the boot list and its own.
$http->get('/features', function (Request $req): Response {
    Tenant::$features[] = (string) $req->query('add');
    sleep(0.2);
    return Response::json(Tenant::$features);
});

// A fiber the app makes itself runs with the request's values, as a function
// it called would: what it sets is the request's, and ends with it.
$http->get('/fiber', function (Request $req): Response {
    $name = (string) $req->query('name');
    $fiber = new Fiber(static function () use ($name): void {
        Tenant::$current = $name;
        Fiber::suspend();
        putenv('TENANT=' . $name);
    });
    $fiber->start();
    $fiber->resume();
    return Response::json(['tenant' => Tenant::$current, 'env' => getenv('TENANT')]);
});

// A task that goes on after its request, and starts a task of its own once
// the request is over: both still run with the request's values.
$http->get('/late', function (Request $req): Response {
    Tenant::$current = (string) $req->query('name');
    async(static function (): void {
        Cairo\Context::current()->withoutCancel(5.0)->run(static function (): void {
            sleep(0.05);
            Tenant::$late[] = Tenant::$current . ', ' . await(async(static fn (): string => Tenant::$current));
        });
    });
    return Response::text('ok');
});
$http->get('/late/read', fn (): Response => Response::json(Tenant::$late));

$http->serve();

<?php

// Worlds: several booted apps on one PHP thread, each with its own statics.
// The "framework" below keeps its state in static properties, as code does
// that was written for one app per process. Each request in flight takes a
// booted app and runs in that app's world (Cairo\World), so no request sees
// what another one set, and an app finds what its last request left.
//
//     cairo run server.php
//     curl 'localhost:8080/tenant?name=acme'

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\RequestLocal;
use Cairo\World;

use function Cairo\{async, await, sleep};

/** The framework's container: the booted app, which it keeps in a static. */
final class Container
{
    public static ?Container $instance = null;
    public int $served = 0;

    public function __construct(public readonly int $number)
    {
    }
}

/** What a package remembers in statics. */
final class Tenant
{
    public static string $current = 'none';
    public static string $region = 'none';
}

/** Registered: one value per request, inside a world too. */
final class Trace
{
    public static string $id = 'none';
}

/** The thread's booted apps. A request in flight has one to itself. */
final class Apps
{
    /** @var list<World> */
    private array $idle = [];
    private int $booted = 0;
    private static ?self $here = null;

    /**
     * The apps of this thread, which boots each when a request first needs
     * it. Ask outside every world: a world has statics of its own.
     */
    public static function here(): self
    {
        return self::$here ??= new self();
    }

    /**
     * Run $fn on a booted app, in its world.
     *
     * @template T
     * @param callable(): T $fn
     * @return T
     */
    public function handle(callable $fn): mixed
    {
        $world = array_pop($this->idle) ?? $this->boot();
        try {
            return $world->run($fn);
        } finally {
            $this->idle[] = $world;
        }
    }

    private function boot(): World
    {
        $world = new World();
        $number = ++$this->booted;
        $world->run(static function () use ($number): void {
            Container::$instance = new Container($number);
        });
        return $world;
    }
}

Tenant::$region = 'eu';   // set before the first world: where every world starts
Trace::$id = 'boot';
RequestLocal::register(Trace::class, 'id');   // before the first World

Config::concurrency(getenv('CAIRO_MODE') ?: 'fibers');
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

// Sets the tenant in the app's statics, waits while other requests run on
// the thread, and reads it back from an async() task: always its own.
// "before" is what the app's last request left.
$http->get('/tenant', fn (Request $req): Response => Apps::here()->handle(static function () use ($req): Response {
    $before = ['tenant' => Tenant::$current, 'trace' => Trace::$id];
    Tenant::$current = Trace::$id = (string) $req->query('name');
    $served = ++Container::$instance->served;
    sleep(0.2);
    $after = await(async(static fn (): array => ['tenant' => Tenant::$current, 'trace' => Trace::$id]));
    return Response::json([
        'app' => Container::$instance->number, 'served' => $served,
        'region' => Tenant::$region, 'before' => $before, 'after' => $after,
    ]);
}));

// A class that is loaded after the server started, by whichever app needs
// it first: every other app still finds its statics as declared.
$http->get('/late', fn (Request $req): Response => Apps::here()->handle(static function () use ($req): Response {
    require_once __DIR__ . '/late.php';
    sleep(0.05);   // other apps load it meanwhile, before any has used it
    $name = (string) $req->query('name');
    $before = ['roles' => Late::$roles, 'limit' => Late::$limit, 'owner' => Late::$owner];
    Late::$roles[$name] = 'member';
    Late::$limit++;
    Late::$owner = $name;
    sleep(0.1);
    return Response::json(['before' => $before, 'roles' => Late::$roles, 'limit' => Late::$limit, 'owner' => Late::$owner]);
}));

// A package that registers a stream wrapper, a stream filter and a class
// alias once, behind a static: every app does so, and the thread has the
// names from the first. A warning is an exception here, as in a framework.
$http->get('/package', fn (): Response => Apps::here()->handle(static function (): Response {
    require_once __DIR__ . '/package.php';
    set_error_handler(static fn (int $no, string $message) => throw new ErrorException($message, 0, $no));
    try {
        sleep(0.05);   // other apps come this far meanwhile
        $registered = Package::boot();
        $in = fopen('pkg://hello', 'r');
        stream_filter_append($in, 'pkg.upper');
        // Another class for a name the thread has is refused, as ever.
        $refused = static function (callable $register): bool {
            try {
                return !$register();
            } catch (ErrorException) {
                return true;
            }
        };
        return Response::json([
            'app' => Container::$instance->number, 'registered' => $registered, 'again' => Package::boot(),
            'read' => stream_get_contents($in), 'alias' => (new ReflectionClass('PkgStream'))->getName(),
            'refused' => [
                $refused(static fn (): bool => stream_wrapper_register('pkg', PackageOther::class)),
                $refused(static fn (): bool => stream_filter_register('pkg.upper', PackageOther::class)),
                $refused(static fn (): bool => class_alias(PackageOther::class, 'PkgStream')),
            ],
        ]);
    } finally {
        restore_error_handler();
    }
}));

// A task that takes an app of its own runs in that app's world, and the
// request that started it stays in its own.
$http->get('/nested', fn (Request $req): Response => ($apps = Apps::here())->handle(static function () use ($req, $apps): Response {
    Tenant::$current = (string) $req->query('name');
    $outer = Container::$instance->number;
    $inner = await(async(static fn (): array => $apps->handle(static function (): array {
        $found = Tenant::$current;
        Tenant::$current = 'inner';
        sleep(0.05);
        return ['app' => Container::$instance->number, 'tenant' => $found];
    })));
    return Response::json(['app' => $outer, 'tenant' => Tenant::$current, 'inner' => $inner]);
}));

// A fiber the app makes itself runs in the world of the code that resumed it.
$http->get('/fiber', fn (Request $req): Response => Apps::here()->handle(static function () use ($req): Response {
    $fiber = new Fiber(static function () use ($req): void {
        Tenant::$current = (string) $req->query('name');
        Fiber::suspend();
        Tenant::$current .= '!';
    });
    $fiber->start();
    sleep(0.05);
    $fiber->resume();
    return Response::json(['tenant' => Tenant::$current, 'app' => Container::$instance->number]);
}));

// Outside every world the statics hold what server.php left in them.
$http->get('/outside', fn (): Response => Response::json([
    'tenant' => Tenant::$current, 'region' => Tenant::$region, 'app' => Container::$instance?->number,
]));

$http->serve();

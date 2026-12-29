<?php

// One booted app for all the requests of a thread. The "framework" below
// keeps its state in the properties of its objects (an app and its
// services), as code does that was written for one request at a time. It
// is booted once, outside every world, and Cairo\World::keep() gives each
// world its own values for the properties of those objects. Each request
// in flight then runs in a world of its own on the ONE app: no request
// sees what another one set, and the thread has the app's memory once.
//
//     cairo run shared.php
//     curl 'localhost:8080/login?name=ada'

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\World;

use function Cairo\{async, await, sleep};

abstract class Service
{
    /** @var array<string, string> */
    protected array $settings = ['locale' => 'en'];

    public function set(string $key, string $value): void
    {
        $this->settings[$key] = $value;
    }

    public function get(string $key): ?string
    {
        return $this->settings[$key] ?? null;
    }
}

/** Who is signed in: the private state of a service of the app. */
final class Auth extends Service
{
    private ?string $user = null;
    /** The first user of a world: readonly, and not initialized at boot. */
    public readonly string $first;

    public function login(string $name): void
    {
        $this->user = $name;
        if (!isset($this->first)) {
            $this->first = $name;
        }
    }

    public function user(): ?string
    {
        return $this->user;
    }
}

/** Made for one request and put into the app. */
final class Visit
{
    public function __construct(public readonly string $path)
    {
    }
}

enum Stage
{
    case Booted;
    case Serving;
}

/** The app: its services, and what it remembers of its requests. */
final class Kernel
{
    public int $handled = 0;
    public string $route;   // not initialized until a request sets it
    public ?Visit $visit = null;
    public Stage $stage = Stage::Booted;
    /** @var ArrayObject<string, int> The thread's: what PHP's own collections hold is one for every world. */
    public readonly ArrayObject $thread;

    public function __construct(public readonly Auth $auth)
    {
        $this->thread = new ArrayObject(['requests' => 0]);
    }
}

/** A static of the app: each world has its own of those as well. */
final class Seat
{
    public static int $number = 0;
}

/** The thread's worlds. A request in flight has one to itself, and leaves it to the next. */
final class Seats
{
    /** @var list<World> */
    private array $idle = [];
    private int $made = 0;

    /**
     * @template T
     * @param callable(): T $fn
     * @return T
     */
    public function run(callable $fn): mixed
    {
        $world = array_pop($this->idle) ?? $this->make();
        try {
            return $world->run($fn);
        } finally {
            $this->idle[] = $world;
        }
    }

    private function make(): World
    {
        $world = new World();
        $number = ++$this->made;
        $world->run(static function () use ($number): void {
            Seat::$number = $number;
        });
        return $world;
    }
}

/**
 * Every object that $value leads to through properties and arrays: what a
 * framework's runtime hands to keep(). An object that is left out stays one
 * for all requests.
 *
 * @param array<int, object> $found
 * @return array<int, object>
 */
function reach(mixed $value, array &$found = []): array
{
    if (is_array($value)) {
        foreach ($value as $item) {
            reach($item, $found);
        }
    } elseif (is_object($value) && !isset($found[spl_object_id($value)])) {
        $found[spl_object_id($value)] = $value;
        reach(get_mangled_object_vars($value), $found);
    }
    return $found;
}

/**
 * What a request finds in the app.
 *
 * @return array<string, mixed>
 */
function state(Kernel $kernel): array
{
    return [
        'user' => $kernel->auth->user(), 'first' => $kernel->auth->first ?? null,
        'locale' => $kernel->auth->get('locale'), 'region' => $kernel->auth->get('region'),
        'route' => $kernel->route ?? null, 'visit' => $kernel->visit?->path,
        'stage' => $kernel->stage->name, 'handled' => $kernel->handled,
    ];
}

/** A request's work on the app: it changes what the app holds, waits, and reads it back. */
function visit(Kernel $kernel, string $name): Response
{
    $before = state($kernel);
    $kernel->auth->login($name);
    $kernel->auth->set('locale', $name);
    $kernel->route = "/login/$name";
    $kernel->visit = new Visit("/login/$name");
    $kernel->stage = Stage::Serving;
    $kernel->handled++;
    $kernel->thread['requests']++;
    sleep(0.2);   // the thread's other requests run meanwhile, on the same app
    return Response::json([
        'seat' => Seat::$number, 'before' => $before,
        'after' => await(async(static fn (): array => state($kernel))),
    ]);
}

/** The app of this thread, booted when a request first needs it, and the idle worlds on it. */
final class Booted
{
    private static ?self $here = null;

    public readonly Kernel $kernel;
    public readonly Seats $seats;   // not the app's: a kept object would have its idle worlds once per world
    public readonly int $values;

    private function __construct()
    {
        $this->kernel = new Kernel(new Auth());
        $this->kernel->auth->set('region', 'eu');   // set before keep(): where every world starts
        $this->values = World::keep(array_values(reach($this->kernel)));
        $this->seats = new Seats();
    }

    /** Ask outside every world: a world has statics of its own. */
    public static function here(): self
    {
        return self::$here ??= new self();
    }

    /** Run $fn on the app in an idle world, or in a new one. */
    public static function visit(callable $fn, bool $fresh = false): Response
    {
        $app = self::here();
        $run = static fn (): Response => $fn($app->kernel);
        return $fresh ? (new World())->run($run) : $app->seats->run($run);
    }
}

Config::concurrency(getenv('CAIRO_MODE') ?: 'fibers');
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

// In a world that the request has to itself and the next request takes
// over: "before" is what the world's last request left in the app.
$http->get('/login', fn (Request $req): Response => Booted::visit(
    static fn (Kernel $kernel): Response => visit($kernel, (string) $req->query('name'))
));

// In a new world: the app as it was booted, for every request.
$http->get('/fresh', fn (Request $req): Response => Booted::visit(
    static fn (Kernel $kernel): Response => visit($kernel, (string) $req->query('name')),
    fresh: true
));

// keep() is for the code outside every world, which booted the app.
$http->get('/inside', fn (): Response => Booted::visit(static function (Kernel $kernel): Response {
    try {
        World::keep([$kernel]);
        return Response::json(['error' => null]);
    } catch (Error $e) {
        return Response::json(['error' => $e->getMessage()]);
    }
}));

// Outside every world the app is as it was booted. An object that is kept
// already is not kept twice.
$http->get('/outside', fn (): Response => Response::json(state(Booted::here()->kernel) + [
    'requests' => Booted::here()->kernel->thread['requests'], 'values' => Booted::here()->values,
    'again' => World::keep(array_values(reach(Booted::here()->kernel))),
]));

$http->serve();

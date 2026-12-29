<?php

// The cases of TestRaceDetectorOnObjects. A request with pause=1 stops at
// pause() until the test lets it go on, as in ../races/server.php.

declare(strict_types=1);

use Cairo\App;
use Cairo\Channel;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Pool;
use Cairo\Sync\Mutex;
use Cairo\Sync\WaitGroup;

function pause(Request $r): void
{
    if ($r->query('pause') === '1') {
        Channel::named('in')->send(true);
        Channel::named('out')->recv();
    }
}

abstract class Counting
{
    private int $hits = 0;

    public function hit(Request $r): int
    {
        $n = $this->hits;
        pause($r);
        $this->hits = $n + 1;
        return $this->hits;
    }
}

final class Mailer
{
    public ?string $to = null;
}

// A service, made once in server.php.
final class Shop extends Counting
{
    public ?string $user = null;
    /** @var array<string, int> */
    public array $whole = [];
    /** @var list<string> */
    public array $rows = [];
    /** @var list<string> */
    public array $sorted = [];
    public int $dynamic = 0;
    public ?string $note = null;
    public int $steps = 0;
    /** @var array<string, string> */
    public array $cache = [];
    /** @var ?array<string, mixed> */
    public ?array $memo = null;
    public int $hits = 0;    // another one than the parent's
    public string $locale = 'en';
    public string $buffer = '';
    /** @var array<string, string> */
    public array $context = [];
    public string $locked = '';
    /** @var array<string, int> */
    public array $moved = ['a' => 1, 'b' => 2];
    /** @var list<string> */
    public array $kept = ['a'];

    public function __construct(public readonly Mailer $mailer, public readonly string $name)
    {
    }

    public function user(Request $r): string
    {
        $this->user = $r->query('u');
        pause($r);
        return $this->user;
    }

    public function whole(Request $r): int
    {
        $all = $this->whole;
        pause($r);
        $all[$r->query('u')] = 1;
        $this->whole = $all;
        return count($this->whole);
    }

    public function flush(Request $r): int
    {
        $rows = $this->rows;
        pause($r);
        $this->rows = [];
        return count($rows);
    }

    public function sorted(Request $r): string
    {
        $this->sorted = ['b', $r->query('u'), 'a'];
        pause($r);
        sort($this->sorted);
        return implode(',', $this->sorted);
    }

    public function format(string $locale): string
    {
        $this->locale = $locale;
        return $this->locale . '|';
    }

    public function render(string ...$parts): string
    {
        $this->buffer = '';
        foreach ($parts as $part) {
            $this->buffer .= $part;
        }
        return $this->buffer . '|';
    }

    public function with(string $u): string
    {
        $this->context = ['u' => $u];
        return $this->context['u'] . '|';
    }

    public function lock(string $u): string
    {
        $this->locked = $u;
        \Cairo\sleep(0.001);
        return $this->locked . '|';
    }

    public function memo(Request $r): int
    {
        if ($this->memo === null || $r->query('pause') === '1') {
            pause($r);
            $this->memo = ['name' => $this->name, 'debug' => false];
        }
        return count($this->memo);
    }
}

// A service that the first request makes.
final class Late
{
    private static ?self $one = null;
    public ?string $user = null;

    public static function one(): self
    {
        return self::$one ??= new self();
    }
}

// Made for a request, or for a task.
final class Order
{
    public int $total = 0;
    public ?string $user = null;
    /** @var list<Order> */
    public array $parts = [];

    public function add(int $n): void
    {
        $total = $this->total;
        \Cairo\sleep(0.001);
        $this->total = $total + $n;
    }
}

final class Wire
{
    public ?string $error = null;
}

// A connection of a pool, with a part of its own.
final class Connection
{
    public ?string $error = null;
    public Wire $wire;

    public function __construct()
    {
        $this->wire = new Wire();
    }

    public function ask(string $u): string
    {
        $this->error = null;
        $this->wire->error = null;
        \Cairo\sleep(0.001);
        $this->error = "none for $u";
        $this->wire->error = "none for $u";
        return $this->error . $this->wire->error;
    }
}

$shop = new Shop(new Mailer(), 'shop');
$lock = new Mutex();
$nameless = [
    new class {
        public ?string $user = null;
    },
    new class {
        public ?string $user = null;
    },
];
$pool = new Pool(static fn () => new Connection(), max: 1);
$kept = new stdClass();

$app = new App();
$app->threads(1);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$route = static fn (string $path, callable $fn) => $http->get($path, static fn (Request $r): Response => Response::text((string) $fn($r)));

$route('/in', static fn () => (int) Channel::named('in')->recv());
$route('/out', static function (): string {
    Channel::named('out')->send(true);
    return 'out';
});

// ---- reported ---------------------------------------------------------------

$route('/user', $shop->user(...));
$route('/hit', $shop->hit(...));
$route('/whole', $shop->whole(...));
$route('/flush', $shop->flush(...));
$route('/log', static function (Request $r) use ($shop): int {
    $shop->rows[] = $r->query('u');
    return count($shop->rows);
});
$route('/sorted', $shop->sorted(...));
$route('/dynamic', static function (Request $r) use ($shop): int {
    $name = 'dynamic';
    $n = $shop->$name;
    pause($r);
    $shop->$name = $n + 1;
    return $shop->$name;
});
// An object that another one leads to.
$route('/mail', static function (Request $r) use ($shop): string {
    $shop->mailer->to = $r->query('u');
    pause($r);
    return $shop->mailer->to;
});
// What the other request noted is thrown away.
$route('/unset', static function (Request $r) use ($shop): string {
    $note = $shop->note ?? null;
    pause($r);
    unset($shop->note);
    return (string) $note;
});
$route('/note', static fn (Request $r) => $shop->note = $r->query('u'));
$route('/late', static function (Request $r): string {
    Late::one()->user = $r->query('u');
    pause($r);
    return Late::one()->user;
});
$route('/nameless', static function (Request $r) use ($nameless): string {
    $one = $nameless[(int) $r->query('n')];
    $one->user = $r->query('u');
    pause($r);
    return $one->user;
});
// Two tasks of one request and an object of that request.
$route('/tasks', static function (): int {
    $order = new Order();
    $tasks = new WaitGroup();
    $tasks->go($order->add(...), 1);
    $tasks->go($order->add(...), 2);
    $tasks->wait();
    return $order->total;
});

// ---- no races ---------------------------------------------------------------

$route('/steps', static function (Request $r) use ($shop): int {
    $shop->steps++;
    pause($r);
    $shop->steps += 2;
    return $shop->steps;
});
$route('/memo', $shop->memo(...));
$route('/cache', static function (Request $r) use ($shop): string {
    $u = $r->query('u');
    if (!isset($shop->cache[$u]) || $r->query('pause') === '1') {
        pause($r);
        $shop->cache[$u] = strtoupper($u);
    }
    return $shop->cache[$u];
});
$route('/readonly', static function (Request $r) use ($shop): string {
    $name = $shop->name;
    pause($r);
    return $name . $shop->name;
});
// Each step sets what it uses, and nothing is kept from one to the next.
$route('/used', static function (Request $r) use ($shop, $lock): string {
    $u = $r->query('u');
    $step = static fn (string $n): string => $shop->format($u . $n) . $shop->render($u, $n) . $shop->with($u . $n)
        . $lock->with(static fn (): string => $shop->lock($u . $n));
    $seen = $step('1');
    pause($r);
    return $seen . $step('2');
});
// What /move and /put do while these wait leaves the value as it was.
$route('/moved', static function (Request $r) use ($shop): int {
    $value = $shop->moved;
    pause($r);
    $shop->moved = $value + ['c' => 3];
    return count($shop->moved);
});
$route('/move', static function () use ($shop): string {
    $function = 'reset';
    return end($shop->moved) . prev($shop->moved) . next($shop->moved) . $function($shop->moved);
});
$route('/kept', static function (Request $r) use ($shop): int {
    $value = $shop->kept;
    pause($r);
    $shop->kept = [...$value, 'b'];
    return count($shop->kept);
});
$route('/put', static function () use ($shop): string {
    try {
        $shop->kept = 'word';
    } catch (TypeError) {
        return 'refused';
    }
    return 'taken';
});
// Each request has its own, whatever numbers and memory they get.
$route('/own', static function (Request $r): string {
    $orders = [];
    for ($i = 0; $i < 20; $i++) {
        $order = new Order();
        $order->user = $r->query('u') . $i;
        $order->parts[] = clone $order;
        $orders[$i % 3] = $order;
    }
    pause($r);
    foreach ($orders as $order) {
        $order->user .= '!';
        $order->total = strlen($order->user);
    }
    unset($orders[1]);
    $more = new Order();
    $more->user = $r->query('u');
    return $more->user . count($orders);
});
// A task for each part, and each with an object of its own.
$route('/parts', static function (): int {
    $tasks = new WaitGroup();
    $done = new Channel(4);
    for ($i = 0; $i < 4; $i++) {
        $tasks->go(static function () use ($done, $i): void {
            $order = new Order();
            $order->add($i);
            $done->send($order);
        });
    }
    $tasks->wait();
    $total = 0;
    while ($done->tryRecv($order)) {
        $total += $order->total;
    }
    return $total;
});
// Each request has the connection to itself while it has it.
$route('/pool', static function (Request $r) use ($pool): string {
    $u = $r->query('u');
    $first = $pool->with(static fn (Connection $c) => $c->ask($u));
    pause($r);
    return $first . $pool->with(static fn (Connection $c) => $c->ask($u));
});
// No class declares it: not watched.
$route('/undeclared', static function (Request $r) use ($kept): string {
    $kept->user = $r->query('u');
    pause($r);
    return $kept->user;
});
if (PHP_VERSION_ID >= 80400) {
    require __DIR__ . '/hooks.php';
}

return $app;

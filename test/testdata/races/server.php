<?php

// The cases of TestRaceDetector. A request with pause=1 stops at pause()
// until the test lets it go on, so the test says in which order two requests
// use a property.

declare(strict_types=1);

use Cairo\App;
use Cairo\Channel;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\RequestLocal;
use Cairo\Sync\WaitGroup;
use Cairo\World;

final class S
{
    public static int $stale = 0;
    public static mixed $single = null;
    /** @var array<string, int> */
    public static array $whole = [];
    /** @var list<string> */
    public static array $rows = [];
    public static ?string $user = null;
    /** @var list<string> */
    public static array $list = [];
    /** @var list<string> */
    public static array $sorted = [];
    public static string $locale = 'en';
    public static int $dynamic = 0;
    public static int $tasks = 0;
    public static int $sliced = 0;
    public static int $ignored = 0;

    public static int $steps = 0;
    public static ?array $memo = null;
    /** @var array<string, string> */
    public static array $cache = [];
    /** @var array<string, string> */
    public static array $bounded = [];
    /** @var array<string, int> */
    public static array $registry = [];
    public static int $counted = 0;
    public static string $restored = 'en';
    public static ?ArrayObject $service = null;
    public static ?string $local = null;
    public static ?string $world = null;
    public static string $same = '';
    public static ?float $rate = null;

    private static int $hidden = 0;

    public static function hidden(Request $r): string
    {
        $n = self::$hidden;
        pause($r);
        static::$hidden = $n + 1;
        return (string) self::$hidden;
    }
}

// Nothing uses these two before the first request does: PHP makes the statics
// of a class at their first use.
class Untouched
{
    public static ?string $user = null;
}

final class Heir extends Untouched
{
}

function pause(Request $r): void
{
    if ($r->query('pause') === '1') {
        Channel::named('in')->send(true);
        Channel::named('out')->recv();
    }
}

RequestLocal::register(S::class, 'local');
S::$service = new ArrayObject();

$app = new App();
$app->threads(1);
if (getenv('RACES_MODE')) {
    $app->concurrency(getenv('RACES_MODE'));
}
if (getenv('RACES_DECLARED')) {
    $app->detectRaces(getenv('RACES_DECLARED') === 'on', ignore: ['S::$ignored']);
}
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$route = static fn (string $path, callable $fn) => $http->get($path, static fn (Request $r): Response => Response::text((string) $fn($r)));

// A request that pauses is there, and may go on.
$route('/in', static fn () => (int) Channel::named('in')->recv());
$route('/out', static function (): string {
    Channel::named('out')->send(true);
    return 'out';
});
$route('/jit', static fn () => (string) ini_get('opcache.jit'));

// ---- reported ---------------------------------------------------------------

$route('/stale', static function (Request $r): int {
    $n = S::$stale;
    pause($r);
    S::$stale = $n + 1;
    return S::$stale;
});
$route('/ignored', static function (Request $r): int {
    $n = S::$ignored;
    pause($r);
    S::$ignored = $n + 1;
    return S::$ignored;
});
$route('/single', static function (Request $r): int {
    if (S::$single === null || $r->query('pause') === '1') {
        pause($r);
        S::$single = new stdClass();
    }
    return 1;
});
$route('/whole', static function (Request $r): int {
    $all = S::$whole;
    pause($r);
    $all[$r->query('u')] = 1;
    S::$whole = $all;
    return count(S::$whole);
});
// What /log adds while /flush waits is thrown away.
$route('/log', static function (Request $r): int {
    S::$rows[] = $r->query('u');
    return count(S::$rows);
});
$route('/flush', static function (Request $r): int {
    $rows = S::$rows;
    pause($r);
    S::$rows = [];
    return count($rows);
});
$route('/user', static function (Request $r): string {
    S::$user = $r->query('u');
    pause($r);
    return S::$user;
});
$route('/untouched', static function (Request $r): string {
    Heir::$user = $r->query('u');
    pause($r);
    return Untouched::$user;
});
// Both begin with the same empty list.
$route('/list', static function (Request $r): string {
    S::$list = [];
    pause($r);
    S::$list[] = $r->query('u');
    return implode(',', S::$list);
});
// A function that changes its argument.
$route('/sorted', static function (Request $r): string {
    S::$sorted = ['b', $r->query('u'), 'a'];
    pause($r);
    sort(S::$sorted);
    return implode(',', S::$sorted);
});
$route('/locale', static function (Request $r): string {
    $before = S::$locale;
    S::$locale = $r->query('u');
    pause($r);
    S::$locale = $before;
    return S::$locale;
});
$route('/hidden', S::hidden(...));
$route('/dynamic', static function (Request $r): int {
    $class = S::class;
    $name = 'dynamic';
    $n = $class::$$name;
    pause($r);
    $class::$$name = $n + 1;
    return $class::$$name;
});
// Two tasks of one request.
$route('/tasks', static function (): int {
    $tasks = new WaitGroup();
    $first = new Channel();
    $tasks->go(static function () use ($first): void {
        $n = S::$tasks;
        $first->recv();
        S::$tasks = $n + 1;
    });
    $tasks->go(static function () use ($first): void {
        $n = S::$tasks;
        S::$tasks = $n + 1;
        $first->send(true);
    });
    $tasks->wait();
    return S::$tasks;
});
// No wait: only the end of a time slice lets another request in.
$route('/sliced', static function (): int {
    $n = S::$sliced;
    for ($i = 0, $x = 0; $i < 3_000_000; $i++) {
        $x += $i % 7;
    }
    S::$sliced = $n + 1;
    return $x;
});

// ---- no races ---------------------------------------------------------------

$route('/steps', static function (Request $r): int {
    S::$steps++;
    pause($r);
    S::$steps += 2;
    return S::$steps;
});
$route('/memo', static function (Request $r): int {
    if (S::$memo === null || $r->query('pause') === '1') {
        pause($r);
        S::$memo = ['name' => 'app', 'debug' => false];
    }
    return count(S::$memo);
});
$route('/cache', static function (Request $r): string {
    $u = $r->query('u');
    if (!isset(S::$cache[$u])) {
        pause($r);
        S::$cache[$u] = strtoupper($u);
    }
    return S::$cache[$u];
});
$route('/bounded', static function (Request $r): int {
    if (count(S::$bounded) >= 1) {
        S::$bounded = [];
    }
    S::$bounded[$r->query('u')] = 'x';
    pause($r);
    return count(S::$bounded);
});
$route('/registry', static function (Request $r): int {
    S::$registry = array_merge(S::$registry, [$r->query('u') => 1]);
    pause($r);
    return count(S::$registry);
});
$route('/counted', static function (Request $r): int {
    S::$counted = S::$counted + 1;
    pause($r);
    return S::$counted;
});
$route('/restored', static function (Request $r): string {
    pause($r);
    $before = S::$restored;
    S::$restored = $r->query('u');
    $length = strlen(S::$restored);
    S::$restored = $before;
    return "$length";
});
$route('/service', static function (Request $r): int {
    S::$service[$r->query('u')] = 1;
    pause($r);
    S::$service['last'] = $r->query('u');
    return S::$service->count();
});
$route('/local', static function (Request $r): string {
    S::$local = $r->query('u');
    pause($r);
    return S::$local;
});
// Every request sets it to the same.
$route('/same', static function (Request $r): string {
    S::$same = 'UTC';
    pause($r);
    return S::$same;
});
$route('/rate', static function (Request $r): string {
    if (S::$rate === null || $r->query('pause') === '1') {
        pause($r);
        S::$rate = 5;
    }
    return (string) S::$rate;
});
// Not beside the others: from here on the thread has worlds.
$route('/world', static fn (Request $r): string => (new World())->run(static function () use ($r): string {
    S::$world = $r->query('u');
    pause($r);
    return S::$world;
}));

return $app;

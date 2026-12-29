<?php

// What a program sets for itself is there for its handlers, on every thread:
// they never run this file. An object that two handlers lead to is one
// object on each thread.

declare(strict_types=1);

namespace Shop;

use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Pool;

echo "top\n";

const LIMIT = 7;
define('SHOP_NAME', 'demo');
ini_set('precision', '5');
date_default_timezone_set('Africa/Cairo');
putenv('SHOP_TOKEN=secret');

enum Level: string
{
    case High = 'high';
}

trait Greets
{
    public function greet(string $name): string
    {
        return "$this->word $name";
    }
}

abstract class Base
{
    /** @var array<string, int> */
    protected static array $counts = ['made' => 0];

    public function __construct(protected string $word = 'hello', private ?self $peer = null)
    {
        static::$counts['made']++;
    }

    public function meet(self $peer): void
    {
        $this->peer = $peer;
    }

    public function peer(): ?self
    {
        return $this->peer;
    }

    /** @return array<string, int> */
    public static function counts(): array
    {
        return static::$counts;
    }
}

final class Users extends Base
{
    use Greets;

    private int $calls = 0;

    public function show(Request $req): Response
    {
        return Response::json([$this->greet($req->param('id')), ++$this->calls, $this->peer()?->peer() === $this]);
    }

    public function calls(): int
    {
        return $this->calls;
    }
}

function helper(int $n): int
{
    global $factor;
    return $n * $factor;
}

$factor = 3;
$users = new Users('hi');
$users->meet($other = new Users('ho'));
$other->meet($users);
$level = Level::High;
$when = new \DateTimeImmutable('2026-01-02 03:04:05');
$bag = new \ArrayObject(['a' => 1]);
$twice = fn (int $n): int => $n * 2;
$fact = function (int $n) use (&$fact): int {
    return $n < 2 ? 1 : $n * $fact($n - 1);
};
$steps = function (int $n) use ($level, &$steps): \Generator {   // a generator uses variables as any closure
    yield $n * 2;
    if ($n > 1 && $level === Level::High) {
        yield from $steps($n - 1);
    }
};
$pool = new Pool(static fn (): \PDO => new \PDO('sqlite::memory:'), 2);

$s = new Server(getenv('CAIRO_HTTP'));
$s->get('/users/{id}', [$users, 'show']);
$s->get('/calls', fn (): Response => Response::text((string) $users->calls()));
$s->get('/state', function () use ($level, $when, $bag, $twice, $fact, $steps, $pool): Response {
    return Response::json([
        'constants' => LIMIT . SHOP_NAME,
        'precision' => ini_get('precision'),
        'zone' => date_default_timezone_get(),
        'env' => getenv('SHOP_TOKEN'),
        'statics' => Users::counts(),
        'global' => helper(5),
        'enum' => $level === Level::High,
        'date' => $when->format('c'),
        'bag' => $bag['a'],
        'closures' => $twice(4) + $fact(4),
        'generator' => iterator_to_array($steps(3), false),
        'pool' => $pool->with(static fn (\PDO $db): int => (int) $db->query('select 40 + 2')->fetchColumn()),
        'cwd' => getcwd(),
        'mode' => PHP_SAPI,
    ]);
});
$s->serve();

<?php

declare(strict_types=1);

// Requests that pass memory_limit in every place where PHP can notice it
// (test/request_memory_test.go).

use Cairo\Config;
use Cairo\Context;
use Cairo\Native;
use Cairo\Pool;
use Cairo\Sync\Mutex;
use Cairo\Http\{Request, Response, Server};

use function Cairo\{async, await, sleep};

Config::threads((int) (getenv('THREADS') ?: 1));

final class Part
{
    public function __construct(private int $bytes)
    {
    }

    public function __toString(): string
    {
        Grown::$last[] = str_repeat('t', $this->bytes);
        return 'part';
    }

    public function __get(string $name): string
    {
        return str_repeat($name[0], $this->bytes);
    }
}

final class Grown
{
    /** @var list<string> */
    public static array $last = [];
    public static int $destructed = 0;

    /** @var list<string> */
    private array $held = [];

    public function more(int $bytes = 100_000): int
    {
        $this->held[] = str_repeat('x', $bytes);
        return count($this->held);
    }

    public function __destruct()
    {
        self::$destructed++;
    }
}

/** @return iterable<int, string> */
function rows(Grown $kept): iterable
{
    for ($i = 0; ; $i++) {
        $kept->more();
        yield $i => str_repeat('r', 10) . $i;
    }
}

/**
 * No types: they would be its first opcodes.
 *
 * @param string $name
 * @param int $i
 */
function touched($name, $i): string
{
    return $name . $i . 'x';
}

function deep(int $n, string $name): string
{
    return deep($n + 1, $name . 'x') . $n;
}

/** @return array<string, Closure(): mixed> */
function ways(): array
{
    return [
        'loop' => function (): void {
            $kept = new Grown();
            while (true) {
                $kept->more();
            }
        },
        // Noticed as a function begins, whose first opcode writes where the
        // call before had the string that it returned (/last).
        'call' => function (): void {
            $kept = new Grown();
            $chunk = str_repeat('c', 50_000);
            $list = [];
            for ($i = 0; ; $i++) {
                $list[] = $chunk . $i;
                Grown::$last = [touched('name', $i)];
                strrev('x' . $i); // see TestAHeavyRequestEndsAlone
            }
        },
        // A loop over a temporary array: PHP holds it for the loop alone.
        'foreach' => function (): void {
            $kept = new Grown();
            foreach (array_map(static fn (int $i): string => str_repeat('v', 100) . $i, range(1, 100_000)) as $value) {
                $kept->more(strlen($value) * 100);
            }
        },
        'iterator' => function (): void {
            $kept = new Grown();
            foreach (rows($kept) as $row) {
                $kept->more(strlen($row));
            }
        },
        'string' => function (): void {
            $kept = [];
            for ($i = 0; ; $i++) {
                $name = str_repeat('n', 1000) . $i;
                $kept[] = "{$name} and {$i} and " . strtoupper("{$name}{$i}") . "{$name}{$name}";
            }
        },
        'to_string' => function (): void {
            $part = new Part(1_000_000);
            while (true) {
                $line = str_repeat('l', 5000) . "a {$part} b {$part}";
                Grown::$last[] = $line;
            }
        },
        'getter' => function (): void {
            $part = new Part(100_000);
            $kept = [];
            while (true) {
                $kept[] = [str_repeat('k', 500), $part->name, $part->title];
            }
        },
        'sort' => function (): void {
            $kept = new Grown();
            $list = range(1, 50_000);
            shuffle($list);
            usort($list, function (int $a, int $b) use ($kept): int {
                $kept->more(20_000);
                return $a <=> $b;
            });
        },
        'arguments' => function (): void {
            $kept = [];
            $add = function (string ...$parts) use (&$kept): void {
                $kept[] = $parts[0] . $parts[1] . $parts[2];
            };
            for ($i = 0; ; $i++) {
                $add(str_repeat('a', 1000), str_repeat('b', 1000) . $i, ...[str_repeat('c', 1000)]);
                strrev('x' . $i);
            }
        },
        // PHP calls implode() with no frame, and its result is the string itself.
        'fast_call' => function (): void {
            $kept = [];
            for ($i = 0; ; $i++) {
                $part = str_repeat('f', 100_000) . $i;
                $kept[] = $part;
                $kept['last'] = implode('', [$part]);
            }
        },
        'one_call' => fn (): string => str_repeat('o', 100 << 20),
        'recursion' => fn (): string => deep(0, 'd'),
        'finally' => function (): void {
            $kept = new Grown();
            try {
                while (true) {
                    $kept->more();
                }
            } catch (\Throwable $e) {
                Grown::$last[] = 'caught';
            } finally {
                Grown::$last[] = 'finally';
            }
        },
        'silence' => function (): void {
            $kept = [];
            while (true) {
                $kept[] = @str_repeat((string) $kept[count($kept)] . 'x', 100_000);
            }
        },
        'task' => function (): void {
            $task = async(function (): void {
                $kept = new Grown();
                while (true) {
                    $kept->more();
                }
            });
            sleep(0.001);
            await($task);
        },
        'fiber' => function (): void {
            $fiber = new Fiber(function (): void {
                $kept = new Grown();
                Fiber::suspend();
                while (true) {
                    $kept->more();
                }
            });
            $fiber->start();
            $fiber->resume();
        },
        // The one connection of the pool, and a lock: the next request needs both.
        'pool' => function (): void {
            static $pool = new Pool(static fn (): Grown => new Grown(), 1);
            static $lock = new Mutex();
            $pool->with(function (Grown $connection) use ($lock): void {
                $lock->with(function () use ($connection): void {
                    $kept = [];
                    while (true) {
                        $kept[] = str_repeat('p', 100_000);
                        $connection->more(1);
                    }
                });
            });
        },
        'waits' => function (): void {
            $kept = new Grown();
            while (true) {
                $kept->more(1_000_000);
                sleep(0.0001);
            }
        },
        'destructor' => function (): void {
            $kept = new class () {
                public function __destruct()
                {
                    $kept = new Grown();
                    while (true) {
                        $kept->more();
                    }
                }
            };
            unset($kept);
        },
    ];
}

$server = new Server(getenv('CAIRO_HTTP') ?: '127.0.0.1:8931');

$server->get('/usage', function (): Response {
    Grown::$last = [];
    gc_collect_cycles();
    return Response::json(['bytes' => memory_get_usage(), 'destructed' => Grown::$destructed, 'level' => error_reporting()]);
});

// 1 MiB for each part, and a wait after each.
$server->get('/light/{parts}', function (Request $request): Response {
    $kept = [];
    for ($i = 0; $i < (int) $request->param('parts'); $i++) {
        $kept[] = str_repeat(chr(65 + $i % 26), 1 << 20);
        sleep(0.01);
    }
    return Response::text((string) array_sum(array_map(strlen(...), $kept)));
});

// From here on another thread's interrupt comes just as a request ends, on
// this thread (test/probe/late_ask.go).
$server->get('/late', fn (): Response => Response::json(Native::call('probe.late_ask', ['on' => true])));

// What touched() returned last: a string that was freed by then is another's.
$server->get('/last', function (): Response {
    $others = array_map(static fn (): string => str_repeat('z', strlen(Grown::$last[0])), range(1, 100));
    return Response::text(Grown::$last[0]);
});

$server->get('/heavy/{way}', function (Request $request): Response {
    ways()[$request->param('way')]();
    return Response::text('it fitted');
});

// A request that sets memory_limit for itself, and then needs parts MiB.
$server->get('/limit/{limit}/{parts}', function (Request $request): Response {
    $was = ini_get('memory_limit');
    $set = @ini_set('memory_limit', (string) $request->param('limit'));
    $kept = [];
    for ($i = 0; $i < (int) $request->param('parts'); $i++) {
        $kept[] = str_repeat('p', 1 << 20);
        sleep(0.002);
    }
    $less = $kept === [] ? null : @ini_set('memory_limit', '2M');
    return Response::json([$was, $set, ini_get('memory_limit'), $less]);
});

// The answer goes first, and then the cleanup needs too much.
$server->get('/deferred', function (Request $request, Context $context): Response {
    $context->defer(function (): void {
        $kept = [];
        while (true) {
            $kept[] = str_repeat('d', 100_000);
        }
    });
    $context->defer(function (): void {
        Grown::$destructed += 100;
    });
    return Response::text('answered');
});

// Code that keeps what every request brings.
$server->get('/keep', function (): Response {
    static $kept = [];
    $kept[] = str_repeat('k', 10 << 20);
    return Response::text((string) count($kept));
});

$server->serve();

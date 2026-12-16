<?php

declare(strict_types=1);

/** The requests that began on this thread: what spin() counts to see who ran beside it. */
final class Began
{
    public static int $count = 0;

    /** The times a light request ran on this thread: as it began, and after its wait. */
    public static int $turns = 0;
}

/** Computes for $ms milliseconds: the number of requests that began on the thread meanwhile. */
function spin(int $ms): int
{
    $before = Began::$count;
    $end = hrtime(true) + $ms * 1_000_000;
    while (hrtime(true) < $end) {
    }
    return Began::$count - $before;
}

/** An object that computes where PHP calls it by itself. */
final class Lazy
{
    public int $ran = 0;

    public function __construct(private readonly int $ms)
    {
    }

    public function __get(string $name): int
    {
        return spin($this->ms);
    }

    public function __destruct()
    {
        Lazy::$last = spin($this->ms);
    }

    public static int $last = 0;
}

/** spin($ms) inside $place: the number of requests that began meanwhile. */
function inside(string $place, int $ms): int
{
    switch ($place) {
        case 'function':
            return spin($ms);
        case 'map':
            return array_map(static fn (int $ms): int => spin($ms), [$ms])[0];
        case 'generator':
            foreach ((static function () use ($ms): Generator {
                yield spin($ms);
            })() as $ran) {
                return $ran;
            }
            return -1;
        case 'sort':
            $ran = null;
            $list = [2, 1];
            usort($list, static function (int $a, int $b) use (&$ran, $ms): int {
                $ran ??= spin($ms);
                return $a <=> $b;
            });
            return $ran ?? -1;
        case 'get':
            return (new Lazy($ms))->anything;
        case 'destructor':
            $lazy = new Lazy($ms);
            unset($lazy);
            return Lazy::$last;
        case 'autoload':
            $ran = -1;
            $loader = static function (string $class) use (&$ran, $ms): void {
                $ran = spin($ms);
            };
            spl_autoload_register($loader);
            class_exists('NoSuchClass');
            spl_autoload_unregister($loader);
            return $ran;
        case 'once':
            // The file's code runs for the thread's first request only.
            $GLOBALS['ms'] = $ms;
            $ran = require_once __DIR__ . '/once.php';
            return is_int($ran) ? $ran : -1;
        case 'handler':
            $ran = -1;
            set_error_handler(static function () use (&$ran, $ms): bool {
                $ran = spin($ms);
                return true;
            });
            trigger_error('computes in its handler');
            restore_error_handler();
            return $ran;
        case 'fiber':
            $fiber = new Fiber(static fn (): int => spin($ms));
            $fiber->start();
            return $fiber->getReturn();
    }
    throw new InvalidArgumentException('no such place');
}

/** An object that every request of the thread reads: PHP marks on it that its __get() runs. */
final class Shared
{
    public static ?Shared $one = null;

    public function __get(string $name): int
    {
        return strlen($name) > 0 ? 1 : 0;
    }
}

/**
 * Reads a property through __get() for $ms milliseconds: the reads that did not get its answer.
 *
 * The loop jumps on $more, so its jump is a place where a slice that is over
 * can end. As `while (hrtime(true) < $end)` the comparison and the jump are
 * one opcode, which has no such place: PHP then looked for the interrupt
 * after hrtime() and as __get() began, and a slice ended only when it was
 * asked for in the few opcodes after __get(), 1 time in 10 to 20.
 */
function misread(int $ms): int
{
    $shared = Shared::$one ??= new Shared();
    $wrong = 0;
    $end = hrtime(true) + $ms * 1_000_000;
    $more = true;
    while ($more) {
        if (@$shared->anything !== 1) {
            $wrong++;
        }
        $more = hrtime(true) < $end;
    }
    return $wrong;
}

/** misread() as a function of this file calls it. */
function misreadHere(int $ms): int
{
    return misread($ms);
}

/** @return Generator<int> */
function squares(int $n): Generator
{
    for ($i = 1; $i <= $n; $i++) {
        yield $i * $i;
    }
}

/** $rounds rounds of sorting, strings, exceptions and a generator: a sum that is the same whenever it ran. */
function work(int $rounds): string
{
    $sum = 0;
    $seed = 12345;
    $words = [];
    for ($i = 0; $i < $rounds; $i++) {
        $seed = ($seed * 1103515245 + 12345) & 0x7fffffff;
        $words[] = dechex($seed);
        if (count($words) === 64) {
            usort($words, static fn (string $a, string $b): int => strcmp($b, $a));
            $sum = crc32(implode(',', array_map('strrev', $words)) . $sum);
            $words = [];
        }
        // An argument that a jump leads to, where an array was one before,
        // while the collector runs for the requests beside this one.
        $sum += array_sum([$seed & 0xff, $i & 0xff]) + crc32($seed % 3 === 0 ? 'abc' : dechex($seed)) % 7;
        if ($i % 500 === 0) {
            $ring = new stdClass();
            $ring->self = $ring;
            unset($ring);
            gc_collect_cycles();
        }
        try {
            if ($seed % 7 === 0) {
                throw new DomainException((string) $seed);
            }
        } catch (DomainException $e) {
            $sum ^= strlen($e->getMessage());
        } finally {
            $sum++;
        }
    }
    foreach (squares(100) as $square) {
        $sum += $square;
    }
    return (string) $sum;
}

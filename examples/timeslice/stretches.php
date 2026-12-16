<?php

declare(strict_types=1);

/**
 * The stretches a request computed in, each from when it had the thread
 * until another request ran on it (Began::$turns).
 */
final class Stretches
{
    /** @var list<int> their lengths, in nanoseconds */
    private array $lengths = [];
    private int $began;
    private int $turns;

    public function __construct()
    {
        $this->began = hrtime(true);
        $this->turns = Began::$turns;
    }

    /** Called again and again by the code that computes: whether $end, a reading of the clock, is still ahead. */
    public function before(int $end): bool
    {
        $now = hrtime(true);
        if (Began::$turns !== $this->turns) {
            $this->lengths[] = $now - $this->began;
            $this->began = $now;
            $this->turns = Began::$turns;
        }
        return $now < $end;
    }

    /** How many stretches ended, and the median length of those after the first, in microseconds. */
    public function told(): string
    {
        $later = array_slice($this->lengths, 1);
        sort($later);
        $median = $later === [] ? 0 : $later[intdiv(count($later), 2)];
        return count($this->lengths) . ' ' . intdiv($median, 1000);
    }
}

/** Computes for $ms milliseconds: Stretches::told(). */
function stretches(int $ms): string
{
    $stretches = new Stretches();
    $end = hrtime(true) + $ms * 1_000_000;
    $sum = 0;
    $more = true;
    while ($more) {
        for ($i = 0; $i < 200; $i++) {
            $sum += $i % 7;
        }
        $more = $stretches->before($end);
    }
    return $stretches->told();
}

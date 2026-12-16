<?php

declare(strict_types=1);

use function Cairo\keepTurn;
use function Cairo\sleep;

/** Computes for $us microseconds. */
function compute(int $us): void
{
    $end = hrtime(true) + $us * 1_000;
    while (hrtime(true) < $end) {
    }
}

/**
 * Sets an error handler of its own around code that computes and raises
 * three notices, as code does around a call that warns, again and again for
 * $ms milliseconds: the times the notices did not all come to that handler.
 * PHP has one stack of handlers for the thread, so a request that ran in
 * between would set its own over this one, or take this one back.
 */
function guarded(int $ms): int
{
    $wrong = 0;
    $end = hrtime(true) + $ms * 1_000_000;
    while (hrtime(true) < $end) {
        $mine = 0;
        set_error_handler(static function () use (&$mine): bool {
            $mine++;
            return true;
        });
        for ($i = 0; $i < 3; $i++) {
            compute(200);
            trigger_error('guarded', E_USER_NOTICE);
        }
        restore_error_handler();
        $wrong += $mine === 3 ? 0 : 1;
        compute(200);
    }
    return $wrong;
}

/** What the requests of a thread count together. */
final class Tally
{
    public static int $count = 0;
}

/**
 * Reads a number that the thread's requests share, computes, and writes it
 * back one higher, again and again for $ms milliseconds, with a wait after
 * each: the times another request wrote in between. With $keep the fiber
 * keeps its turn from the read to the write.
 */
function tally(int $ms, bool $keep): int
{
    $lost = 0;
    $end = hrtime(true) + $ms * 1_000_000;
    while (hrtime(true) < $end) {
        if ($keep) {
            keepTurn();
        }
        $read = Tally::$count;
        compute(2000);
        $lost += Tally::$count === $read ? 0 : 1;
        Tally::$count = $read + 1;
        sleep(0);
    }
    return $lost;
}

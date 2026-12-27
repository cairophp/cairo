<?php

declare(strict_types=1);

use function Cairo\sleep;

/** The setting as the thread started with it, before any request. */
define('PRECISION_AT_START', (string) ini_get('precision'));

/**
 * Sets a setting of the thread's for a few statements that compute and puts
 * back what it found, as libraries do, again and again for $ms milliseconds
 * with a wait after each: the times another request ran inside such a block
 * (it found that request's value, or the shared number moved). None, because
 * a fiber that changed a setting keeps its turn until it waits. With $same
 * it sets the value that is already there, which keeps no turn.
 */
function setAndPutBack(int $ms, bool $same): int
{
    $entered = 0;
    $end = hrtime(true) + $ms * 1_000_000;
    while (hrtime(true) < $end) {
        $read = Tally::$count;
        $found = ini_set('precision', $same ? PRECISION_AT_START : '7');
        $until = hrtime(true) + 3_000_000;
        while (hrtime(true) < $until) {
        }
        $entered += $found === PRECISION_AT_START && Tally::$count === $read ? 0 : 1;
        Tally::$count = $read + 1;
        ini_set('precision', (string) $found);
        sleep(0);
    }
    return $entered;
}

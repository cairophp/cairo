<?php

// Signals that come just before a sleep begins, which is a script's worst
// moment for one: each still ends the sleep or is handled before it, and runs
// its handler once. What test/php_signals_test.go wants printed.

declare(strict_types=1);

const SLEEP = 1.0;

pcntl_async_signals(true);
$handled = 0;
$at = 0.0;
pcntl_signal(SIGUSR1, static function () use (&$handled, &$at): void {
    $handled++;
    $at = microtime(true);
});

$rounds = (int) $argv[1];
$late = $after = $times = 0;
for ($round = 1; $round <= $rounds; $round++) {
    $sent = microtime(true);
    posix_kill(getmypid(), SIGUSR1);
    for ($n = 0; $n < 400 * ($round % 8); $n++) {
        // The signal takes a moment to arrive: each round meets it elsewhere.
    }
    if ($handled < $round) {
        usleep((int) (SLEEP * 1e6));
        $slept = microtime(true) - $sent;
        $after += (int) ($handled < $round && $slept < SLEEP);
    }
    while ($handled < $round && microtime(true) - $sent < 5) {
    }
    $late += (int) ($at - $sent > SLEEP * 0.9);
    $times += (int) ($handled !== $round);
    $handled = $round;
}
echo "$rounds signals: $late handled only after the sleep, $after sleeps ended before the handler ran, $times not handled once\n";

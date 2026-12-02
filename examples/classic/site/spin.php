<?php

// A loop that never waits, past the deadline that CAIRO_TIMEOUT gives the
// server's requests: it is stopped where it runs, and the thread is free.
// With ?fiber it runs in a fiber of the script's own, as the callbacks of an
// event loop do, and is stopped there the same (it gives up after 4 s).

declare(strict_types=1);

$spin = static function (float $end): void {
    $i = 0;
    while (microtime(true) < $end) {
        $i++;
    }
};
isset($_GET['fiber']) ? (new Fiber($spin))->start(microtime(true) + 4) : $spin(INF);

<?php

// A script that computes past the time php.ini gives it
// (max_execution_time), where it is stopped. It ends by itself after 4 s.

declare(strict_types=1);

$end = microtime(true) + 4;
while (microtime(true) < $end) {
}
echo 'ran to its own end';

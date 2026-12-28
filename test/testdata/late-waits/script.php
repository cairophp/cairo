<?php

// For test/late_waits_test.go: the waits of waits.php in a script.

declare(strict_types=1);

require __DIR__ . '/waits.php';

foreach (['recv', 'send', 'sleep', 'select', 'lock'] as $in) {
    echo $in, ': ', late($in), "\n";
}
echo 'mixed: ', implode(', ', mixed(2000)) ?: 'as it should be', "\n";
echo 'still parked: ', \cairo_parked(), "\n";

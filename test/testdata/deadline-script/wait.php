<?php

// Notes what its wait ended with at the deadline.
try {
    usleep(5_000_000);
    $end = 'none';
} catch (Throwable $e) {
    $end = $e::class . ($e->getPrevious() === null ? '' : ' after ' . $e->getPrevious()::class);
}
file_put_contents(getenv('ENDS'), "$end\n", FILE_APPEND);

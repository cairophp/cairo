<?php

declare(strict_types=1);

// Reads standard input in the way that the argument names, beside a task
// that ticks.

require __DIR__ . '/ticker.php';

$ways = [
    'fgets' => fn () => fgets(STDIN),
    'fread' => fn () => fread(STDIN, 100),
    'fgetc' => fn () => fgetc(STDIN),
    'fscanf' => fn () => fscanf(STDIN, '%s'),
    'fgetcsv' => fn () => fgetcsv(STDIN, null, ',', '"', ''),
    'stream_get_line' => fn () => stream_get_line(STDIN, 100, "\n"),
    'stream_get_contents' => fn () => stream_get_contents(STDIN),
    'file_get_contents' => fn () => file_get_contents('php://stdin'),
    'file' => fn () => file('php://stdin'),
    'SplFileObject' => fn () => (new SplFileObject('php://stdin'))->fgets(),
    'current' => fn () => (new SplFileObject('php://stdin'))->current(),
    'hash_file' => fn () => hash_file('crc32b', 'php://stdin'),
];
beside($argv[1], $ways[$argv[1]]);
exit(0);

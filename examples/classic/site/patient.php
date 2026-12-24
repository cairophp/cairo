<?php

// A stream whose own timeout is ?timeout seconds and ?micros microseconds,
// and PHP_INT_MAX seconds is how code says "never": the read waits that long
// for its peer, CAIRO_SLOW_PEER, which answers after a while, and for no
// longer than the request's deadline.

declare(strict_types=1);

$peer = stream_socket_client('tcp://' . getenv('CAIRO_SLOW_PEER'));
stream_set_timeout($peer, (int) ($_GET['timeout'] ?? PHP_INT_MAX), (int) ($_GET['micros'] ?? 0));
$line = fgets($peer);

header('Content-Type: application/json');
echo json_encode(['line' => $line, 'timed_out' => stream_get_meta_data($peer)['timed_out']]);

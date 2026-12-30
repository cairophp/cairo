<?php

// Settings that a script makes are its own, before and after a wait, and the
// next script starts from php.ini's.

$n = (int) $_GET['n'];
$zones = ['Africa/Cairo', 'Asia/Tokyo', 'America/Lima'];
$now = fn () => [ini_get('precision'), ini_get('user_agent'), error_reporting() === E_ALL, date_default_timezone_get(), ini_get('memory_limit')];
$first = $now();
ini_set('precision', (string) (5 + $n % 9));
ini_set('user_agent', "settings-$n");
error_reporting($n % 2 ? 0 : E_ERROR);
date_default_timezone_set($zones[$n % 3]);
ini_set('memory_limit', (100 + $n) . 'M');
$set = $now();
usleep(random_int(500, 8000));
echo json_encode([$first, $set === $now(), $set[4], strlen((string) (1 / 3)) - 2 === 5 + $n % 9]), "\n";

<?php

declare(strict_types=1);

require __DIR__ . '/report.inc';

$list = [1, 2, 3];
$text = str_repeat('x', 100);
if ($argc > 5) {
    $never = true;
}
if (($argv[1] ?? '') === 'include') {
    require __DIR__ . '/inner.inc';
}
trigger_error('the script gives up', E_USER_ERROR);

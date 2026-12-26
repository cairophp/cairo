<?php

// The same from a script of `cairo php`, whose argument is the question.

declare(strict_types=1);

echo json_encode((require __DIR__ . '/tls.php')(json_decode($argv[1], true))), "\n";

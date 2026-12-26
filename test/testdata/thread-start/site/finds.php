<?php

// What a script finds of its thread (../finds.php).

declare(strict_types=1);

header('Content-Type: application/json');
echo json_encode(['greeting' => getenv('CAIRO_TEST_GREETING')] + (require dirname(__DIR__) . '/finds.php')());

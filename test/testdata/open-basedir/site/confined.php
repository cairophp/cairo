<?php

// The same from a script of a folder that is served with no declaration.

declare(strict_types=1);

header('Content-Type: application/json');
echo json_encode((require dirname(__DIR__) . '/confined.php')());

<?php

// The checks as a script: of a classic app, of a folder that is served
// with no declaration, and of `cairo php`.

declare(strict_types=1);

require_once __DIR__ . '/../checks.php';

echo json_encode(native_checks());

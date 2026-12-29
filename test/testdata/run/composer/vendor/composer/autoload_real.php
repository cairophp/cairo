<?php

// What Composer writes, in small: a loader for the classes of src/, and the
// files that a package has it run.

spl_autoload_register(static function (string $class): void {
    if (str_starts_with($class, 'App\\')) {
        require dirname(__DIR__, 2) . '/src/' . substr($class, 4) . '.php';
    }
});
require_once dirname(__DIR__, 2) . '/src/functions.php';

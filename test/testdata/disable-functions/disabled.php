<?php

// Which of the functions that the php.ini of test/disable_functions_test.go
// disables are gone for the app's code: all of them that this PHP has.

declare(strict_types=1);

return static function (): array {
    $left = [];
    foreach (explode(',', (string) ini_get('disable_functions')) as $name) {
        if (function_exists(trim($name))) {
            $left[] = trim($name);
        }
    }
    return ['disable_functions' => ini_get('disable_functions'), 'left' => $left];
};

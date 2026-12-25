<?php

// What code finds under the open_basedir of test/open_basedir_test.go, which
// lists this directory and no directory of Cairo's own: a class of Cairo's
// that is loaded on its first use is there, and PHP refuses the code a file
// outside the setting as before, one of Cairo's own included.

declare(strict_types=1);

return static function (): array {
    $outside = (string) getenv('CAIRO_TEST_OUTSIDE');
    $loaded = class_exists(Cairo\Pool::class);
    $cairos = (string) (new ReflectionClass(Cairo\Pool::class))->getFileName();
    return [
        'open_basedir' => ini_get('open_basedir'),
        'loads a class of Cairo' => $loaded,
        'reads a file outside' => @file_get_contents($outside) !== false,
        'includes a file outside' => (@include $outside) !== false,
        'reads a file of Cairo' => @file_get_contents($cairos) !== false,
        'sees a file of Cairo' => @is_file($cairos),
    ];
};

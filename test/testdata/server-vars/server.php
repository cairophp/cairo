<?php

// What a request finds in $_SERVER beside its own: the settings that the
// process's environment and the file itself put there. plain_php_test.go
// serves it.

declare(strict_types=1);

$_SERVER['FROM_FILE'] = 'file';
$answer = static function (): array {
    $_SERVER['OF_REQUEST'] = ($_SERVER['OF_REQUEST'] ?? 0) + 1;   // gone with the request
    return array_map(
        static fn (string $name): mixed => $_SERVER[$name] ?? null,
        ['FROM_ENV', 'FROM_FILE', 'HTTP_FROM_ENV', 'REQUEST_METHOD', 'OF_REQUEST'],
    );
};

Cairo\Config::concurrency(getenv('CAIRO_CONCURRENCY'));
$http = new Cairo\Http\Server(getenv('CAIRO_HTTP'));
$http->get('/', $answer);
$http->serve();

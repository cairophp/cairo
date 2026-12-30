<?php

// What a script sees of its server and its request: the same in classic mode
// and in fiber mode.

ksort($_SERVER);
$names = array_filter(array_keys($_SERVER), fn (string $name) => getenv($name, true) === false);
$_SERVER['MINE'] = 'same-value';
echo json_encode([
    'server' => array_values($names),
    'script' => [$_SERVER['SCRIPT_NAME'], $_SERVER['PHP_SELF'], basename($_SERVER['SCRIPT_FILENAME']), $_SERVER['REQUEST_URI'], $_SERVER['argv'] ?? null],
    'sapi' => [PHP_SAPI, php_sapi_name()],
    'get' => [$_GET, $_POST, $_COOKIE, $_REQUEST, $_FILES, isset($_SESSION)],
    'classes' => [class_exists('Witness', false), function_exists('page')],
    'defines' => array_key_exists('user', get_defined_constants(true)),
    'handlers' => [set_error_handler(null), set_exception_handler(null)],
    'headers' => headers_list(),
    'code' => http_response_code(),
    'time' => abs($_SERVER['REQUEST_TIME_FLOAT'] - microtime(true)) < 5,
    'limits' => [ini_get('max_execution_time'), ini_get('display_errors'), ini_get('html_errors')],
    'last' => [__FILE__ === realpath($_SERVER['SCRIPT_FILENAME']), debug_backtrace()],
], JSON_PRETTY_PRINT), "\n";

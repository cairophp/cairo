<?php

// What filter_input() finds of the request.

$said = [];
set_error_handler(static function (int $no, string $message) use (&$said): bool {
    $said[] = preg_replace('/^\w+\(\): /', '', $message);
    return true;
});
$answer = [
    'n' => filter_input(INPUT_GET, 'n', FILTER_VALIDATE_INT),
    'tags' => filter_input(INPUT_GET, 'tags', FILTER_DEFAULT, FILTER_REQUIRE_ARRAY),
    'deep' => filter_input_array(INPUT_GET)['deep'] ?? null,
    'post' => filter_input(INPUT_POST, 'p'),
    'cookie' => filter_input(INPUT_COOKIE, 'c'),
    'method' => filter_input(INPUT_SERVER, 'REQUEST_METHOD'),
    'has' => filter_has_var(INPUT_GET, 'n'),
    'has_not' => filter_has_var(INPUT_GET, 'missing'),
    // Named, with options, and what a value that is no number or not there is.
    'named' => filter_input(var_name: 'n', type: INPUT_GET, options: ['options' => ['max_range' => 5, 'default' => 'many']], filter: FILTER_VALIDATE_INT),
    'no_number' => filter_input(INPUT_POST, 'p', FILTER_VALIDATE_INT),
    'no_number_null' => filter_input(INPUT_POST, 'p', FILTER_VALIDATE_INT, FILTER_NULL_ON_FAILURE),
    'missing_null' => filter_input(INPUT_GET, 'missing', FILTER_VALIDATE_INT, FILTER_NULL_ON_FAILURE),
    'missing_default' => filter_input(INPUT_GET, 'missing', FILTER_VALIDATE_INT, ['options' => ['default' => 3]]),
    'an_array' => filter_input(INPUT_GET, 'tags'),
    'some' => filter_input_array(INPUT_GET, ['n' => FILTER_VALIDATE_INT, 'tags' => ['flags' => FILTER_FORCE_ARRAY], 'missing' => FILTER_DEFAULT]),
    'some_there' => filter_input_array(INPUT_GET, ['n' => FILTER_VALIDATE_INT, 'missing' => FILTER_DEFAULT], false),
    'own' => filter_input(INPUT_POST, 'p', FILTER_CALLBACK, ['options' => static function (string $value): string {
        usleep(1000);   // another request may run here
        return strtoupper($value);
    }]),
    'unknown_filter' => filter_input(INPUT_GET, 'n', 1),
    'a_float' => filter_has_var(INPUT_GET + 0.0, 'n'),
];
try {
    filter_input(99, 'n');
} catch (ValueError $e) {
    $answer['unknown_input'] = $e->getMessage();
}
restore_error_handler();
header('Content-Type: application/json');
echo json_encode($answer + ['said' => $said]), "\n";

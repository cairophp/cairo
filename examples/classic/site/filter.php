<?php

// What filter_input() finds of the request.

header('Content-Type: application/json');
echo json_encode([
    'n' => filter_input(INPUT_GET, 'n', FILTER_VALIDATE_INT),
    'tags' => filter_input(INPUT_GET, 'tags', FILTER_DEFAULT, FILTER_REQUIRE_ARRAY),
    'deep' => filter_input_array(INPUT_GET)['deep'] ?? null,
    'post' => filter_input(INPUT_POST, 'p'),
    'cookie' => filter_input(INPUT_COOKIE, 'c'),
    'method' => filter_input(INPUT_SERVER, 'REQUEST_METHOD'),
    'has' => filter_has_var(INPUT_GET, 'n'),
    'has_not' => filter_has_var(INPUT_GET, 'missing'),
]), "\n";

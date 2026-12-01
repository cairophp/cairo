<?php

// The request's headers and cookies as a script has them.

header('Content-Type: application/json');
echo json_encode([
    'server' => array_filter($_SERVER, static fn ($key) => str_starts_with((string) $key, 'HTTP_'), ARRAY_FILTER_USE_KEY),
    'env_proxy' => getenv('HTTP_PROXY'),
    'cookies' => $_COOKIE,
]), "\n";

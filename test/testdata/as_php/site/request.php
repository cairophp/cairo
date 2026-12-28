<?php

// What PHP code sees of its request. PHP itself reads the request where a
// folder is served; Cairo does for the two servers beside this one.

$files = $_FILES;
foreach ($files as &$file) {
    // The name of a temporary file is another one each time: what is in it
    // is told instead.
    $tmp = (array) $file['tmp_name'];
    array_walk_recursive($tmp, static function (&$name): void {
        $name = $name === '' ? '' : (is_uploaded_file($name) ? 'has ' . file_get_contents($name) : 'no upload');
    });
    $file['tmp_name'] = $tmp;
}
unset($file);

$server = array_intersect_key($_SERVER, array_flip([
    'HTTPS', 'REQUEST_METHOD', 'REQUEST_URI', 'QUERY_STRING', 'PHP_AUTH_USER', 'PHP_AUTH_PW', 'PHP_AUTH_DIGEST',
]));
ksort($server);
$server['port is the listener\'s'] = $_SERVER['SERVER_PORT'] === (string) parse_url('http://' . $_SERVER['HTTP_HOST'], PHP_URL_PORT);

header('Content-Type: application/json');
echo json_encode(['get' => $_GET, 'post' => $_POST, 'files' => $files, 'server' => $server], JSON_PRETTY_PRINT | JSON_THROW_ON_ERROR);

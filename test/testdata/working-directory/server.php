<?php

// For test/working_directory_test.go: the working directory of the code of
// a declared app, and what a relative name finds from it. middleware.php
// beside this file has the name of one of Cairo's own PHP files.
// CAIRO_CONCURRENCY names the mode; classic mode also serves site/ as
// scripts.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;
use function Cairo\offload;

$mode = getenv('CAIRO_CONCURRENCY') ?: 'fibers';
$app = (new App())->concurrency($mode);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

// Where this file ran on the thread that answers.
$file = (string) getcwd();

$http->get('/cwd', static fn (): Response => Response::json([
    'file' => $file,
    'request' => getcwd(),
    'task' => await(async(static fn (): string => (string) getcwd())),
    'offload' => offload('getcwd'),
]));

// Writes a file by a relative name and says where it is.
$http->get('/write', static function () use ($mode): Response {
    $name = "written-in-$mode.txt";
    file_put_contents($name, "x\n");
    return Response::text((string) realpath($name));
});

$http->get('/require', static fn (): Response => Response::text(require 'middleware.php'));

if ($mode === 'classic') {
    $http->scripts(__DIR__ . '/site');
}

// The last file this code looks at, by a relative name: PHP remembers the
// last one it looked at, and a classic request runs this file before its
// script.
$noted = is_file('note.txt');

return $app;

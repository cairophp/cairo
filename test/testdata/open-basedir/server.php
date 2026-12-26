<?php

// The declared app of test/open_basedir_test.go.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

if (getenv('CAIRO_TEST_SET_BASEDIR') !== false) {
    ini_set('open_basedir', __DIR__);
}

$app = new App();
if (($mode = (string) getenv('CAIRO_CONCURRENCY')) !== '') {
    $app->concurrency($mode);
}
$http = $app->http((string) getenv('CAIRO_HTTP'));

$http->get('/confined', static fn (): Response => Response::json((require __DIR__ . '/confined.php')()));
$move = require __DIR__ . '/move.php';
$http->post('/move', static fn (Request $req): Response => Response::json($move($req)));
// A TLS client with the file names of ?q=, a JSON object (tls.php).
$tls = require __DIR__ . '/tls.php';
$http->get('/tls', static fn (Request $req): Response => Response::json($tls(json_decode((string) $req->query('q'), true))));
// A TLS listener or a gRPC client with the file names of ?q= (go_files.php).
$files = require __DIR__ . '/go_files.php';
$http->get('/files', static fn (Request $req): Response => Response::json($files(json_decode((string) $req->query('q'), true))));
// What a handler gets of the function that runs a classic request's script
// (site/run.php).
$http->get('/run', static function (): Response {
    ob_start();
    require __DIR__ . '/site/run.php';
    return Response::text((string) ob_get_clean());
});
if (getenv('CAIRO_TEST_SCRIPTS') !== false) {
    $http->scripts(__DIR__ . '/site');   // classic mode alone has them
}

return $app;

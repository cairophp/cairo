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
// What code gets of the function that runs a classic request's script when
// it calls the function itself: the file, and where it is afterwards.
$http->get('/run', static function (): Response {
    $before = getcwd();
    $ran = \cairo_run_script((string) getenv('CAIRO_TEST_OUTSIDE'));
    return Response::json(['ran' => $ran, 'before' => $before, 'after' => getcwd()]);
});

return $app;

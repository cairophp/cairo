<?php

// The declared app of test/disable_functions_test.go. Its code calls none
// of the functions that the test's php.ini disables; in classic mode it
// serves site/ as scripts too.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

/** How many requests the thread has answered: a thread's requests share statics. */
final class Served
{
    public static int $requests = 0;
}

// The files that the app makes are its group's to read and nobody else's.
if (getenv('CAIRO_TEST_UMASK') !== false) {
    umask((int) octdec((string) getenv('CAIRO_TEST_UMASK')));
}

$app = new App();
if (($mode = (string) getenv('CAIRO_CONCURRENCY')) !== '') {
    $app->concurrency($mode);
}
$http = $app->http((string) getenv('CAIRO_HTTP'));

$http->get('/disabled', static fn (): Response => Response::json((require __DIR__ . '/disabled.php')()));

// Moves its upload into the directory that the test made.
$http->post('/move', static fn (Request $req): Response => Response::json(move_uploaded_file(
    $req->file('doc')->path,
    getenv('CAIRO_TEST_MOVED') . '/' . basename((string) $req->query('name')),
)));

// An exception that nobody catches, and how many requests the thread that
// answers has counted: a new thread begins at one.
$http->get('/throw', static fn (): Response => throw new RuntimeException('thrown by the test'));
$http->get('/count', static fn (): Response => Response::text((string) ++Served::$requests));

if ($mode === 'classic') {
    $http->scripts(__DIR__ . '/site');
}

return $app;

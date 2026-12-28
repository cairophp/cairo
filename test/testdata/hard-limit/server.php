<?php

declare(strict_types=1);

// A request that passes PHP's hard memory limit beside requests that have
// and make temporary files (test/hard_limit_test.go).

use Cairo\App;
use Cairo\Http\{Request, Response};

$app = new App();
$app->threads(2)->concurrency((string) getenv('CAIRO_CONCURRENCY'));
$http = $app->http((string) getenv('CAIRO_HTTP'));

$http->get('/hard', function (): Response {
    ini_set('memory_limit', '16M');
    return Response::text((string) strlen(sprintf('%0100000000d', 1)));
});

$http->get('/temporary', function (): Response {
    $file = tmpfile();
    fwrite($file, 'kept');
    return Response::text((string) file_get_contents(stream_get_meta_data($file)['uri']));
});

// Has a temporary file for as long as the file named in `until` is not there,
// and says whether its own is there then.
$http->get('/keeps', function (Request $req): Response {
    $file = tmpfile();
    $name = stream_get_meta_data($file)['uri'];
    file_put_contents($req->query('started'), $name);
    for ($i = 0; $i < 500 && !file_exists($req->query('until')); $i++) {
        usleep(10_000);
        clearstatcache();
    }
    return Response::text(file_exists($name) ? 'there' : 'gone');
});

return $app;

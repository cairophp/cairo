<?php

declare(strict_types=1);

// A request that passes PHP's hard memory limit beside requests that have
// and make temporary files (test/hard_limit_test.go).

use Cairo\App;
use Cairo\Http\{Request, Response};

use function Cairo\offload;

final class Held
{
    /**
     * Has a temporary file, whose name it writes to $started, for as long as
     * there is no file $until.
     */
    public static function file(string $started, string $until): string
    {
        $file = tmpfile();
        file_put_contents("$started.new", stream_get_meta_data($file)['uri']);
        rename("$started.new", $started);
        for ($i = 0; $i < 1000 && !file_exists($until); $i++) {
            usleep(10_000);
            clearstatcache();
        }
        return 'done';
    }
}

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

// The file is an offload thread's: a request past the limit takes the other
// requests of its thread with it, and any request thread may get the next one.
$http->get('/keeps', fn (Request $req): Response => Response::text(
    offload([Held::class, 'file'], $req->query('started'), $req->query('until'))
));

return $app;

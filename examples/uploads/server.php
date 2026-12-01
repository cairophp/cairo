<?php

// Uploads in fiber mode: a form's files are the request's own, within
// php.ini's limits (upload_max_filesize, post_max_size, file_uploads), and
// the server holds so many bytes of bodies at once.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\{Request, Response, UploadedFile};

use function Cairo\sleep;

/** The upload a request left for /foreign to try: a thread's requests share statics. */
final class Held
{
    public static string $path = '';
}

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
if (($max = (int) getenv('CAIRO_MAX_BODIES')) > 0) {
    $http->maxBodies($max);
}

// What arrived of each file: PHP's UPLOAD_ERR_* code and the size.
$http->post('/files', fn (Request $req): Response => Response::json(array_map(
    static fn (UploadedFile $f): array => ['field' => $f->field, 'error' => $f->error, 'size' => $f->size],
    $req->files(),
)));

// Keeps its upload for ?seconds=, while other requests run on the thread.
$http->post('/hold', function (Request $req): Response {
    Held::$path = $req->file('doc')?->path ?? '';
    sleep((float) ($req->query('seconds') ?? 0.5));
    return Response::json(['mine' => is_uploaded_file(Held::$path)]);
});

// Another request's upload is no upload of this one.
$http->get('/foreign', function (): Response {
    $target = sys_get_temp_dir() . '/cairo-foreign-' . bin2hex(random_bytes(4));
    $moved = @move_uploaded_file(Held::$path, $target);
    @unlink($target);
    return Response::json(['path' => Held::$path !== '', 'is_upload' => is_uploaded_file(Held::$path), 'moved' => $moved]);
});

return $app;

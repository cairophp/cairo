# Move CPU work off the request

Waiting is cheap on Cairo; computing is not. A request that resizes an
image or builds a PDF holds its PHP thread for as long as it computes, and
in fiber mode every other request on that thread waits behind it. You will
build a thumbnail service, watch Cairo name the route that computes too
long, and move the work to the offload threads with `Cairo\offload()`.

**You need:** Cairo ([Your first app](first-app.md) installs it) and a
large JPEG photo (a few MB) to send. The binary has PHP's `gd` built in.

## 1. A thumbnail service, done in the request

Uploads follow `php.ini`, and PHP's defaults (2 MB a file, 8 MB a body) are
too small for photos. Give the server its own `php.ini`:

```ini
; php.ini
upload_max_filesize = 20M
post_max_size = 25M
memory_limit = 256M
```

```php
<?php // src/Thumbnail.php
/** Makes a JPEG thumbnail of an image, $width pixels wide. */
final class Thumbnail implements Cairo\OffloadTask
{
    public function __construct(private readonly string $path, private readonly int $width)
    {
    }

    public function run(): string
    {
        $image = @imagecreatefromstring((string) file_get_contents($this->path));
        if ($image === false) {
            throw new InvalidArgumentException('not an image');
        }
        $small = imagescale($image, $this->width);
        ob_start();
        imagejpeg($small, null, 85);
        return (string) ob_get_clean();
    }
}
```

```php
<?php // server.php
use Cairo\App;
use Cairo\Http\{Request, Response};

require __DIR__ . '/src/Thumbnail.php';

$app = new App();
$app->threads(1)                 // one request thread, to see the effect
    ->heavyRoutes(0.05);         // warn about PHP that runs 50 ms without a pause

$http = $app->http(':8080');
$http->get('/ping', fn (): Response => Response::text("pong\n"));

$http->post('/thumbnails', function (Request $req): Response {
    $photo = $req->file('photo');
    if ($photo === null || !$photo->ok()) {
        return Response::json(['error' => 'send a photo field, up to 20 MB'], 422);
    }
    $width = min(1024, max(32, (int) ($req->query('width') ?? 200)));
    try {
        $jpeg = (new Thumbnail($photo->path, $width))->run();
    } catch (InvalidArgumentException) {
        return Response::json(['error' => 'not an image'], 422);
    }
    return new Response(200, ['Content-Type' => 'image/jpeg'], $jpeg);
});

return $app;
```

```sh
cairo serve server.php --php-ini php.ini
curl -s -F photo=@photo.jpg 'localhost:8080/thumbnails?width=300' -o thumb.jpg
```

Now send a few thumbnails and, at the same time, ask for `/ping`:

```sh
for i in 1 2 3 4; do curl -s -o /dev/null -F photo=@photo.jpg localhost:8080/thumbnails & done
time curl -s localhost:8080/ping
```

`/ping` does nothing, yet it waits for the thumbnails ahead of it: about
100 ms each for a 12-megapixel photo, so close to half a second. The log
says why:

```
level=WARN msg="heavy route: move its CPU work to offload()" route="POST /thumbnails" longest_run_ms=122
```

A fiber gives its thread back when it waits. `imagescale()` never waits: it
computes, and the thread is its until it is done.

## 2. Offload it

The offload threads are a second pool of PHP threads, for jobs. Hand the
job to them and the request's fiber waits for the result as it would for a
query, leaving the request thread free:

```php
<?php // server.php
use Cairo\{App, OffloadException};
use Cairo\Http\{Request, Response};
use function Cairo\offload;

require __DIR__ . '/src/Thumbnail.php';

$app = new App();
$app->threads(1)
    ->offloadThreads(2)          // threads for offload() jobs; the default is one per core
    ->heavyRoutes(0.05);

$http = $app->http(':8080');
$http->get('/ping', fn (): Response => Response::text("pong\n"));

$http->post('/thumbnails', function (Request $req): Response {
    $photo = $req->file('photo');
    if ($photo === null || !$photo->ok()) {
        return Response::json(['error' => 'send a photo field, up to 20 MB'], 422);
    }
    $width = min(1024, max(32, (int) ($req->query('width') ?? 200)));
    try {
        $jpeg = offload(new Thumbnail($photo->path, $width));
    } catch (OffloadException) {
        return Response::json(['error' => 'not an image'], 422);
    }
    return new Response(200, ['Content-Type' => 'image/jpeg'], $jpeg);
});

return $app;
```

Run the same test again: `/ping` answers in a millisecond while the
thumbnails are made, two at a time, on the offload threads, and the warning
is gone.

How the job travels: the `Thumbnail` object is serialized with its
properties, sent to the offload thread with the least to do, and `run()`
runs there; its result comes back serialized. So:

- **The job is an object or a name, never a closure.** Code cannot move
  between PHP threads. Pass an `OffloadTask` object, a function name
  (`offload('hash', 'sha256', $data)`) or a static method
  (`offload([Report::class, 'build'], $id)`). Its class or function must be
  loaded by `server.php`, which every thread runs.
- **Pass small inputs.** Here the job carries the upload's path, not its
  bytes; the offload thread reads the file itself.
- **An exception in the job** comes back as `Cairo\OffloadException`, whose
  message names the original exception's class and message.
- **Size the pool to the CPU.** Offload threads compute, so more of them
  than cores only makes each job slower. `offloadThreads('auto')`, the
  default, is one per core.
- **When the threads load your app.** With the default, an offload thread
  runs `server.php` when its first job comes: the first job on each thread
  waits for that, which is the time your app takes to boot. With a number
  (`offloadThreads(2)`, `--offload-threads 2`) they run it as the server
  starts, and no job waits.

## 3. What belongs in offload()

A job costs about 35 µs to send and return, so offload what takes
milliseconds: images, PDFs, spreadsheets, large JSON or XML documents,
`password_hash()` with a high cost, compression, reports. Leave in the
request what is quick, and what waits: a query or an HTTP call already
leaves the thread free, and an offload thread that waits for one is a
thread that computes nothing.

`$app->heavyRoutes()` in development and staging tells you which routes to
look at; `$app->detectBlocking()` names a call that holds the thread while
waiting, which is a different problem ([Use a C extension without
blocking](c-extensions.md)).

## What you built, and where to go next

A thumbnail service whose CPU work runs beside the requests instead of in
front of them, and a warning that finds the next such route for you.

- Do I/O in parallel inside a request: [Call several services at once](parallel-calls.md).
- The details: [How it works](how-it-works.md) (step 4),
  [Heavy routes](heavy-routes.md),
  [HTTP server: bodies and uploads](http-server.md#request-bodies-forms-and-uploads).

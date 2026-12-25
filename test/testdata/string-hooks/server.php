<?php

// For test/string_hooks_test.go: PHP's own gethostbyname(), gethostbynamel(),
// is_uploaded_file() and move_uploaded_file() with an argument that is no
// string. This file declares no strict types, so PHP converts an object that
// has __toString() as it does in most code of an app (Symfony's and Laravel's
// UploadedFile::move() hands move_uploaded_file() its target as an
// SplFileInfo); strict.php makes such calls from a file that declares them.
// CAIRO_CONCURRENCY names the mode.

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;

/** A text as an object, which counts how often PHP read it as a string. */
final class Text
{
    public int $read = 0;

    public function __construct(private string $text)
    {
    }

    public function __toString(): string
    {
        $this->read++;
        return $this->text;
    }
}

/** What PHP said while $call ran, and what it returned or threw. */
function heard(Closure $call): array
{
    $heard = [];
    set_error_handler(static function (int $level, string $message) use (&$heard): bool {
        $heard[] = $message;
        return true;
    });
    try {
        $result = $call();
    } catch (Error $e) {
        $result = $e::class . ': ' . $e->getMessage();
    } finally {
        restore_error_handler();
    }
    return ['result' => $result, 'heard' => $heard];
}

$app = new App();
if (in_array($mode = (string) getenv('CAIRO_CONCURRENCY'), ['classic', 'isolated'], true)) {
    $app->concurrency($mode);
}
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

// A lookup in a task of its own. The task begins at once, and where its
// lookup lets the thread go on, its starter notes "went on" before the task
// notes what it found.
$http->get('/lookup', static function (Request $req): Response {
    $host = $req->query('as') === 'object' ? new Text('localhost') : 'localhost';
    $order = [];
    $task = async(static function () use (&$order, $host): array {
        $order[] = 'begun';
        $found = [gethostbyname($host), gethostbynamel($host)];
        $order[] = 'found';
        return $found;
    });
    $order[] = 'went on';
    [$address, $addresses] = await($task);
    return Response::json([
        'order' => $order,
        'address' => $address,
        'listed' => in_array('127.0.0.1', (array) $addresses, true),
        'read' => $host instanceof Text ? $host->read : 0,
    ]);
});

// What PHP's two lookups refuse is PHP's to refuse, inside a fiber too.
$http->get('/lookup/refused', static function (Request $req): Response {
    $long = str_repeat('a', 256);
    return Response::json(heard(static fn (): mixed => match ($req->query('how')) {
        'too-many' => gethostbyname('localhost', 1),
        'nul' => gethostbyname("local\0host"),
        'long' => gethostbyname($long) === $long ? 'the name' : 'another',
        'long-list' => gethostbynamel($long),
        'strict' => (require __DIR__ . '/strict.php')('lookup', 'localhost'),
    }));
});

// An upload (the field doc) and what PHP's two functions make of it, with
// its name (?from=) and the place it is moved to (?to=) as the strings they
// are, or as objects.
$http->post('/upload', static function (Request $req): Response {
    $path = (string) $req->file('doc')?->path;
    $target = sys_get_temp_dir() . '/cairo-string-hooks-' . bin2hex(random_bytes(6));
    $from = $req->query('from') === 'object' ? new Text($path) : $path;
    $to = $req->query('to') === 'object' ? new Text($target) : $target;
    $other = $req->query('from') === 'object' ? new Text(__FILE__) : __FILE__;
    $out = ['is' => is_uploaded_file($from), 'other' => is_uploaded_file($other), 'moved' => move_uploaded_file($from, $to)];
    $out['content'] = @file_get_contents($target);
    @unlink($target);
    $out['read'] = [$from instanceof Text ? $from->read : 0, $to instanceof Text ? $to->read : 0];
    return Response::json($out);
});

// What PHP's two functions refuse of a call about an upload, or say as they
// convert an argument of it. The upload is still the request's then.
$http->post('/upload/refused', static function (Request $req): Response {
    $path = (string) $req->file('doc')?->path;
    $target = sys_get_temp_dir() . '/cairo-string-hooks-' . bin2hex(random_bytes(6));
    $out = heard(static fn (): mixed => match ($req->query('how')) {
        'too-many' => is_uploaded_file($path, 1),
        'nul' => move_uploaded_file($path, $target . "\0x"),
        'null' => is_uploaded_file(null),
        'strict' => (require __DIR__ . '/strict.php')('move', $path, $target),
    });
    $out['left'] = is_uploaded_file($path) && !file_exists($target);
    return Response::json($out);
});

return $app;

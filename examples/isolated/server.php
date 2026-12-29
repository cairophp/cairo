<?php

// Isolated mode: one request per PHP thread at a time, for code that keeps
// request state in globals or singletons. Requests get superglobals and may
// echo their output and call header(), like classic PHP.

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Server;
use Cairo\Resettable;

/** A service with per-request state, reset after every request. */
final class CurrentUser implements Resettable
{
    public static ?self $instance = null;
    public ?string $name = null;
    public int $resets = 0;

    public static function get(): self
    {
        return self::$instance ??= new self();
    }

    public function reset(): void
    {
        $this->name = null;
        $this->resets++;
    }
}

// CAIRO_MAX_RUNNING: with more threads than CPUs, how many of them run a
// request at a time; a thread that waits gives its place away.
Config::concurrency('isolated');
Config::maxRunning(threads: (int) getenv('CAIRO_MAX_RUNNING'));
Config::maxRequests((int) getenv('CAIRO_MAX_REQUESTS'));
Config::resetAfterRequest(CurrentUser::get());

$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

// Global state that would be clobbered if requests ran side by side: each
// request stores its own value, sleeps (other requests queue meanwhile), and
// reads it back.
$http->get('/legacy', function (): void {
    $GLOBALS['who'] = $_GET['who'] ?? '';
    CurrentUser::get()->name ??= $_GET['who'] ?? '';
    usleep(200_000);
    header('Content-Type: application/json');
    header('X-Legacy: yes');
    http_response_code(201);
    echo json_encode([
        'who' => $GLOBALS['who'],
        'user' => CurrentUser::get()->name,
        'method' => $_SERVER['REQUEST_METHOD'],
        'resets' => CurrentUser::get()->resets,
    ]);
});

// The server's name as PHP has it: the Host header without its port.
$http->get('/host', function (): void {
    header('Content-Type: application/json');
    echo json_encode(['name' => $_SERVER['SERVER_NAME'], 'host' => $_SERVER['HTTP_HOST'] ?? null]);
});

// Holds its thread for ?ms= milliseconds.
$http->get('/hold', function (): void {
    usleep(1000 * max(0, min(5000, (int) ($_GET['ms'] ?? 0))));
    echo 'held';
});

// Computes for ?ms= milliseconds and says from when until when, on the
// clock that all threads share.
$http->get('/spin', function (): void {
    $from = hrtime(true);
    $until = $from + 1_000_000 * max(0, min(1000, (int) ($_GET['ms'] ?? 0)));
    for ($n = 0; hrtime(true) < $until; $n++) {
        $n ^= $n << 1;
    }
    header('Content-Type: application/json');
    echo json_encode(['from' => $from, 'until' => hrtime(true)]);
});

$http->post('/form', function (): void {
    // PHP's default type, text/html: what the client sent is escaped.
    echo 'hello ' . htmlspecialchars($_POST['name'] ?? '?') . ' (' . htmlspecialchars($_COOKIE['session'] ?? 'no session') . ')';
});

// File uploads fill $_FILES; move_uploaded_file() and is_uploaded_file()
// work as in classic PHP.
$http->post('/upload', function (): void {
    $dir = sys_get_temp_dir() . '/cairo-isolated-uploads';
    @mkdir($dir);
    $moved = [];
    foreach ((array) ($_FILES['docs']['tmp_name'] ?? []) as $i => $tmp) {
        $target = $dir . '/' . basename($_FILES['docs']['name'][$i]);
        $moved[] = is_uploaded_file($tmp) && move_uploaded_file($tmp, $target) ? file_get_contents($target) : null;
        @unlink($target);
    }
    header('Content-Type: application/json');
    echo json_encode([
        'post' => $_POST,
        'avatar' => [
            'name' => $_FILES['avatar']['name'] ?? null,
            'size' => $_FILES['avatar']['size'] ?? null,
            'type' => $_FILES['avatar']['type'] ?? null,
            'error' => $_FILES['avatar']['error'] ?? null,
        ],
        'empty_error' => $_FILES['empty']['error'] ?? null,
        'docs' => $moved,
        'docs_names' => $_FILES['docs']['name'] ?? null,
        'fake_is_upload' => is_uploaded_file(__FILE__),
        'fake_move' => @move_uploaded_file(__FILE__, '/tmp/should-not-exist'),
    ]);
});

// How long a field of a form arrived, for the memory a large one takes.
$http->post('/field-length', function (): void {
    echo strlen($_POST['big'] ?? '');
});

// $_FILES as it is, for what a client can make of a field's name.
$http->post('/files', function (): void {
    header('Content-Type: application/json');
    echo json_encode($_FILES);
});

$http->serve();

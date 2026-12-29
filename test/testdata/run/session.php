<?php

// PHP's sessions in a program: its own, and those of its requests, which
// have the save handler that the program set.

declare(strict_types=1);

use Cairo\Http\Response;
use Cairo\Http\Server;

final class Kept implements SessionHandlerInterface, SessionIdInterface, SessionUpdateTimestampHandlerInterface
{
    public function __construct(private readonly string $dir)
    {
    }

    public function open(string $path, string $name): bool
    {
        return true;
    }

    public function close(): bool
    {
        return true;
    }

    public function read(string $id): string
    {
        return is_file("$this->dir/$id") ? (string) file_get_contents("$this->dir/$id") : '';
    }

    public function write(string $id, string $data): bool
    {
        return file_put_contents("$this->dir/$id", $data) !== false;
    }

    public function destroy(string $id): bool
    {
        return unlink("$this->dir/$id");
    }

    public function gc(int $max_lifetime): int
    {
        return 0;
    }

    public function create_sid(): string
    {
        return bin2hex(random_bytes(8));
    }

    public function validateId(string $id): bool
    {
        return true;
    }

    public function updateTimestamp(string $id, string $data): bool
    {
        return true;
    }
}

session_set_save_handler(new Kept((string) getenv('SESSIONS')));
session_id('program');
session_start();
$_SESSION['visits'] = 10;
session_write_close();
set_time_limit(60);

$s = new Server((string) getenv('CAIRO_HTTP'));
$s->get('/', function (): Response {
    try {
        session_start();
    } catch (Error $e) {
        return Response::text('refused: ' . strtok($e->getMessage(), ':'));
    }
    $_SESSION['visits'] = ($_SESSION['visits'] ?? 0) + 1;
    $answer = session_id() . ' ' . $_SESSION['visits'];
    session_write_close();   // Kept has no lock, and the visitor's next request may be on another thread
    return Response::text($answer);
});
$s->get('/limit', fn (): Response => Response::text(var_export(@set_time_limit(5), true)));
$s->serve();
echo 'the program: ', $_SESSION['visits'], "\n";

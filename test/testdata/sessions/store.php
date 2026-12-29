<?php

// A session store that waits as it writes, as one on the network does, and
// that locks nothing: a request that begins before the one before it has
// stored its session does not see what that one did. Its sessions are files
// in $SESSIONS, so every PHP thread has the same ones.

declare(strict_types=1);

final class WaitingStore implements SessionHandlerInterface, SessionIdInterface, SessionUpdateTimestampHandlerInterface
{
    private function file(string $id): string
    {
        return getenv('SESSIONS') . '/' . hash('sha256', $id);
    }

    public function open(string $path, string $name): bool
    {
        return true;
    }

    public function close(): bool
    {
        return true;
    }

    public function read(string $id): string|false
    {
        return $this->validateId($id) ? file_get_contents($this->file($id)) : '';
    }

    public function write(string $id, string $data): bool
    {
        switch ($_GET['store'] ?? '') {
            case 'throws':
                throw new RuntimeException('the store is down');
            case 'exits':
                exit("the store is down\n");
            case 'exhausts':
                $data .= str_repeat('x', 1 << 30);
        }
        usleep(100_000);
        return file_put_contents($this->file($id), $data) !== false;
    }

    public function destroy(string $id): bool
    {
        return unlink($this->file($id));
    }

    public function gc(int $max_lifetime): int|false
    {
        return 0;
    }

    public function create_sid(): string
    {
        return bin2hex(random_bytes(16));
    }

    public function validateId(string $id): bool
    {
        return is_file($this->file($id));
    }

    public function updateTimestamp(string $id, string $data): bool
    {
        return $this->write($id, $data);
    }
}

/** Counts the visits of a visitor, and works for ?work= milliseconds. The session is left open. */
function visits(): void
{
    if (!isset($_SESSION)) {   // session.auto_start began it
        session_start();
    }
    $_SESSION['visits'] = ($_SESSION['visits'] ?? 0) + 1;
    usleep(1000 * min(5000, (int) ($_GET['work'] ?? 0)));
    echo 'visit ', $_SESSION['visits'];
}

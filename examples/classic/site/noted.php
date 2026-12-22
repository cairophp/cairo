<?php

// A session handler that PHP calls as the request shuts down, after every
// shutdown function, and that is the request's first code to mention
// $_SERVER (lib/query.php): it has this request's.

final class Noted extends SessionHandler
{
    public function write(string $id, string $data): bool
    {
        return parent::write($id, 'query|' . serialize(require dirname(__DIR__) . '/lib/query.php'));
    }
}

session_set_save_handler(new Noted(), false);   // false: no shutdown function writes it earlier
session_start();
header('Content-Type: text/plain; charset=utf-8');
echo 'before=', $_SESSION['query'] ?? '', "\n";

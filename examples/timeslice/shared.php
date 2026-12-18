<?php

declare(strict_types=1);

/**
 * Asks ?addr= on a persistent connection for the answer of $tag (a server
 * that sends 64 KiB of that letter in pieces) and computes for $ms
 * milliseconds after each piece, as a parser does: whether what it read is
 * its own answer. The thread's requests share the connection, and one that
 * comes while the answer is under way is refused, never answered in its
 * middle.
 */
function pieces(string $addr, string $tag, int $ms): string
{
    [$host, $port] = explode(':', $addr);
    $conn = pfsockopen($host, (int) $port);
    if ($conn === false) {
        return 'no connection';
    }
    $got = '';
    try {
        fwrite($conn, $tag . "\n");
        while (strlen($got) < 65536) {
            $piece = fread($conn, 8192);
            if ($piece === false || $piece === '') {
                return 'ended after ' . strlen($got) . ' bytes';
            }
            $got .= $piece;
            compute($ms * 1000);
        }
    } catch (RuntimeException) {
        return 'refused';
    }
    $foreign = strlen($got) - substr_count($got, $tag);
    return $foreign === 0 ? 'own' : "mixed: $foreign bytes of another answer";
}

/**
 * Raises a notice that names $id and decodes JSON (invalid for "a", valid
 * for the others), computes, and then reads what PHP says of the last error
 * and of the last JSON error, again and again for $ms milliseconds: the
 * times that was not its own. A request that runs in between raises and
 * decodes its own.
 */
function lastErrors(string $id, int $ms): int
{
    $wrong = 0;
    $end = hrtime(true) + $ms * 1_000_000;
    while (hrtime(true) < $end) {
        @trigger_error("from $id", E_USER_NOTICE);
        json_decode($id === 'a' ? '{' : '{}');
        compute(500);
        $message = error_get_last()['message'] ?? '';
        $failed = json_last_error() !== JSON_ERROR_NONE;
        $wrong += $message === "from $id" && $failed === ($id === 'a') ? 0 : 1;
    }
    return $wrong;
}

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
 * Raises a notice that names $id, decodes JSON, parses a date and XML and
 * reads a key (each invalid for "a", valid for the others, which also clear
 * what libxml and openssl hold), computes, and then reads what PHP says of
 * the last error of each, again and again for $ms milliseconds: the times
 * that was not its own. A request that runs in between raises and clears its own.
 */
function lastErrors(string $id, int $ms): int
{
    $wrong = 0;
    $failing = $id === 'a';
    libxml_use_internal_errors(true);
    $end = hrtime(true) + $ms * 1_000_000;
    while (hrtime(true) < $end) {
        @trigger_error("from $id", E_USER_NOTICE);
        json_decode($failing ? '{' : '{}');
        DateTime::createFromFormat('Y-m-d', $failing ? 'no date' : '2026-01-02');
        if ($failing) {
            simplexml_load_string('<a>');
            openssl_pkey_get_private('not a key');
        } else {
            simplexml_load_string('<ok/>');
            libxml_clear_errors();
            while (openssl_error_string() !== false) {
            }
        }
        compute(500);
        $own = (error_get_last()['message'] ?? '') === "from $id"
            && (json_last_error() !== JSON_ERROR_NONE) === $failing
            && ((DateTime::getLastErrors() ?: ['error_count' => 0])['error_count'] > 0) === $failing
            && (libxml_get_errors() !== []) === $failing
            && (openssl_error_string() !== false) === $failing;
        $wrong += $own ? 0 : 1;
        libxml_clear_errors();
        while (openssl_error_string() !== false) {
        }
    }
    return $wrong;
}

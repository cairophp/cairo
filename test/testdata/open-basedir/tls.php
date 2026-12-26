<?php

// A TLS client's file names under the open_basedir of
// test/tls_files_test.go, which lists this directory and one more. The
// question: "how" the client connects to "addr" (a tls:// stream, a tcp://
// stream that turns TLS on, Cairo\Net\dial()), the "ssl" options that name
// files, the directory "dir" to be in meanwhile, and "object" for a
// certificate that is named by an object. The answer: the line the server
// sent, what PHP said, and what was thrown.

declare(strict_types=1);

use Cairo\Net\NetException;

require_once __DIR__ . '/heard.php';

/** @param array<string, mixed> $ssl */
function tlsLine(string $how, string $addr, array $ssl): ?string
{
    if ($how === 'net') {
        $conn = Cairo\Net\dial('tls', $addr, $ssl + ['timeout' => 5]);
        try {
            return $conn->readLine();
        } finally {
            $conn->close();
        }
    }
    $context = stream_context_create(['ssl' => $ssl + ['peer_name' => '127.0.0.1']]);
    $scheme = $how === 'starttls' ? 'tcp' : 'tls';
    $stream = stream_socket_client("$scheme://$addr", $errno, $error, 5, STREAM_CLIENT_CONNECT, $context);
    if ($stream === false) {
        return null;
    }
    try {
        if ($how === 'starttls' && stream_socket_enable_crypto($stream, true, STREAM_CRYPTO_METHOD_TLS_CLIENT) !== true) {
            return null;
        }
        return ($line = fgets($stream)) === false ? null : $line;
    } finally {
        fclose($stream);
    }
}

return static function (array $q): array {
    $ssl = array_intersect_key($q, ['cafile' => 1, 'local_cert' => 1, 'local_pk' => 1]);
    if (isset($q['object'])) {
        $ssl['local_cert'] = new class ($ssl['local_cert']) implements JsonSerializable {
            public function __construct(private string $path)
            {
            }

            public function jsonSerialize(): string
            {
                return $this->path;
            }
        };
    }
    $before = getcwd();
    if (isset($q['dir'])) {
        chdir($q['dir']);
    }
    try {
        $said = heard(static fn (): ?string => tlsLine($q['how'], $q['addr'], $ssl));
        return ['answer' => $said['result'], 'heard' => $said['heard']];
    } catch (Throwable $e) {
        return ['thrown' => $e::class . ': ' . $e->getMessage(), 'kind' => $e instanceof NetException ? $e->kind : null];
    } finally {
        chdir($before);
    }
};

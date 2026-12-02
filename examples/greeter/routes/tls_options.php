<?php

// The "ssl" options of a stream's context on the TLS that Go does for PHP's
// streams: a pinned certificate (peer_fingerprint), the peer's certificate
// for PHP to look at (capture_peer_cert), the versions. And a TLS server
// that PHP opens itself, which is ext/openssl's.

declare(strict_types=1);

use Cairo\Http\Request;
use Cairo\Http\Response;

if (!function_exists('cairo_example_tls')) {
    /**
     * Says "ECHO hello" to a TLS server, or to one that starts TLS after
     * "STARTTLS", with $ssl as the context's options.
     *
     * @param array<string, mixed> $ssl
     * @return array<string, mixed>
     */
    function cairo_example_tls(string $addr, array $ssl, bool $startTLS): array
    {
        $ctx = stream_context_create(['ssl' => $ssl]);
        $s = @stream_socket_client(($startTLS ? 'tcp://' : 'tls://') . $addr, $errno, $error, 5, STREAM_CLIENT_CONNECT, $ctx);
        if ($s === false) {
            return ['error' => $error];
        }
        if ($startTLS) {
            fgets($s);
            fwrite($s, "STARTTLS\r\n");
            fgets($s);
            if (@stream_socket_enable_crypto($s, true, STREAM_CRYPTO_METHOD_TLS_CLIENT) !== true) {
                fclose($s);
                return ['error' => error_get_last()['message'] ?? ''];
            }
        }
        fwrite($s, "ECHO hello\r\n");
        $out = ['echo' => trim((string) fgets($s))];
        fclose($s);
        $got = stream_context_get_options($ctx)['ssl'] ?? [];
        if (isset($got['peer_certificate'])) {
            $out['subject'] = openssl_x509_parse($got['peer_certificate'])['subject']['CN'] ?? '';
        }
        if (isset($got['peer_certificate_chain'])) {
            $out['chain'] = count($got['peer_certificate_chain']);
        }
        return $out;
    }
}

return function ($http): void {
    // GET /tls-options?addr=host:port&ssl={"peer_fingerprint":"..."}[&starttls=1][&offload=1]
    // [&pin-string=1][&pin-array=1]: also a pin written in the code, which
    // PHP does not count references of.
    $http->get('/tls-options', function (Request $req): Response {
        $ssl = json_decode($req->query('ssl') ?? '{}', true, 8, JSON_THROW_ON_ERROR);
        if ($req->query('pin-string') !== null) {
            $ssl['peer_fingerprint'] = '0000000000000000000000000000000000000000';
        }
        if ($req->query('pin-array') !== null) {
            $ssl['peer_fingerprint'] = ['sha1' => '0000000000000000000000000000000000000000'];
        }
        $args = [(string) $req->query('addr'), $ssl, $req->query('starttls') !== null];
        if ($req->query('offload') !== null) {
            return Response::json(Cairo\offload('cairo_example_tls', ...$args));
        }
        return Response::json(cairo_example_tls(...$args));
    });

    // GET /tls-server?addr=host:port&cert=file: a TLS server for one client,
    // whose first line it answers.
    $http->get('/tls-server', function (Request $req): Response {
        $ctx = stream_context_create(['ssl' => ['local_cert' => (string) $req->query('cert')]]);
        $flags = STREAM_SERVER_BIND | STREAM_SERVER_LISTEN;
        $server = @stream_socket_server('tls://' . $req->query('addr'), $errno, $error, $flags, $ctx);
        if ($server === false) {
            return Response::json(['error' => $error !== '' ? $error : (error_get_last()['message'] ?? '')]);
        }
        $client = @stream_socket_accept($server, 10);
        if ($client === false) {
            return Response::json(['error' => error_get_last()['message'] ?? 'no client']);
        }
        $line = trim((string) fgets($client));
        fwrite($client, "secure:$line\n");
        fclose($client);
        fclose($server);
        return Response::json(['line' => $line]);
    });
};

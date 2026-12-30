# TLS for outgoing connections

This page is about the connections PHP opens. For serving HTTPS, see
[HTTPS and HTTP/2](https.md).

Cairo provides the `ssl://`, `tls://` and `tlsv1.x://` transports itself, and
an `https://` wrapper when PHP has none. Go's `crypto/tls` does the handshake
and encryption, and PHP gets a plain socket to Go, so `file_get_contents('https://…')`,
`stream_socket_client('tls://…')` and anything built on them work without
ext/openssl and suspend only the fiber.
`stream_socket_enable_crypto()` upgrades an open `tcp://` connection
(STARTTLS, as SMTP and IMAP clients do): Go handshakes on a goroutine
and the stream carries on over TLS. `stream_socket_enable_crypto($s, false)`
turns TLS off again, as FTP clients do after `CCC`: Go sends what PHP wrote,
then a close_notify, waits for the peer's (up to the stream's timeout), and
the stream carries on in clear text; it can turn TLS on again later. When
PHP is built with ext/openssl, its transports still serve code outside
Cairo's fibers.

## The context's `ssl` options

Go follows the options of a stream's context as ext/openssl does. Every
option of PHP's list is in one of the three groups below, and none is dropped
without a word: a connection whose context has an option that Go's TLS cannot
follow fails, and the error names the option.

```php
$context = stream_context_create(['ssl' => [
    'verify_peer' => false,            // a certificate that signed itself
    'verify_peer_name' => false,
    'peer_fingerprint' => ['sha256' => $digest],   // and no other than this one
]]);
$stream = stream_socket_client('tls://db.internal:6380', $errno, $error, 5, STREAM_CLIENT_CONNECT, $context);
```

| Options | What Go does |
|---------|--------------|
| `verify_peer`, `cafile`, `capath`, `allow_self_signed`, `verify_depth` | Verifies the server's certificates up to an authority: the system's, or those of `cafile` and `capath`, and where the context names neither, those of php.ini's `openssl.cafile` and `openssl.capath`, as ext/openssl takes them. On unless turned off. With `allow_self_signed` a certificate that signed itself passes, and still has to be valid. `verify_depth` is how many certificates may stand above the server's own |
| `verify_peer_name`, `peer_name` | Verifies that the certificate is for the host, or for `peer_name`. A check of its own, on unless turned off: with only `verify_peer` off, the name is still verified, as under PHP |
| `peer_fingerprint` | Compares the certificate's digest, whatever the two above say: a string of an md5 or sha1 digest in hex, or an array of digests by their algorithm (`md5`, `sha1`, `sha224`, `sha256`, `sha384`, `sha512`), all of which must match |
| `local_cert`, `local_pk`, `passphrase` | The client's certificate and its key (the key is in the certificate's file where `local_pk` is not set), read from inside `open_basedir` alone, as under PHP |
| `SNI_enabled`, `SNI_server_name` | The name the server is told (SNI) is the host or `peer_name`; `SNI_server_name` gives another one, and `SNI_enabled` off sends none. The certificate is verified for the host or `peer_name` either way |
| `crypto_method`, `min_proto_version`, `max_proto_version` | The TLS versions, together with the transport's name (`tlsv1.2://`). What allows TLS 1.2 or newer goes no lower: an older version takes its own transport (`tlsv1.0://`) or `min_proto_version` |
| `alpn_protocols` | The protocols offered to the server |
| `capture_peer_cert`, `capture_peer_cert_chain` | `peer_certificate` and `peer_certificate_chain` in the context, as ext/openssl's objects. Needs ext/openssl; refused without it |

Of no effect on a handshake that Go makes, and accepted: `ciphers` (Go
chooses the ciphers itself, from the list its maintainers keep; a server
that needs one outside it is not reached), `disable_compression` (Go never
compresses), `security_level` up to 1, the options about sessions and early
data (`no_ticket`, `session_data`, `early_data` and their kin: Go resumes no
session and sends no early data), the options of a server, the names
from before PHP 5.6 that PHP reads no more (`CN_match`), and `crypto_type`,
which is no option of ext/openssl's: Predis sets it beside the method it
passes to `stream_socket_enable_crypto()`, which is the one that counts.

Refused: `psk_client_cb`, a `security_level` above 1 (Go does not promise
OpenSSL's higher levels), an option that is not on PHP's list, and the two
`capture_` options on a PHP without ext/openssl. An option whose value is
`null` counts as not set.

A file name among the options (`cafile`, `capath`, `local_cert`, `local_pk`)
is read as PHP code reads a file (from 0.21): a relative name from the working
directory of the code, which is a classic script's own folder and wherever
`chdir()` went, and `local_cert` and `local_pk` from inside `open_basedir`
alone. A certificate or a key outside it fails the connection: a stream warns
as under PHP, and `Cairo\Net\dial()` throws. `cafile` and `capath` are not
held to `open_basedir`, as under PHP: a system's authorities are outside the
app. The same holds for `stream_socket_enable_crypto()`.

A certificate is matched against its subject alternative names. Go does not
fall back to the common name, which ext/openssl still does for a certificate
without them.

## A TLS server in PHP

`stream_socket_server('tls://…')` with a `local_cert` is ext/openssl's own
server, in a fiber too, and so are the connections it accepts: every `ssl`
option of a server works as under PHP, and accepting, the handshake and the
reads wait on the fiber. A PHP without ext/openssl refuses to open one.
`stream_socket_enable_crypto()` with a server's method, on a connection that
a `tcp://` server accepted, is refused.

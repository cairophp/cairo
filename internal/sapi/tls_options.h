#ifndef CAIRO_TLS_OPTIONS_H
#define CAIRO_TLS_OPTIONS_H

#include <php.h>

// Fills out with the "ssl" options of stream's context for a client's
// handshake in Go, which does the TLS of a hooked stream in place of
// ext/openssl. method is the handshake's STREAM_CRYPTO_METHOD_*, or 0 for
// the context's own (crypto_method, and any TLS without one). An option that
// would be dropped without a word is named under "unsupported", and Go fails
// the handshake for it. The file names among them are what Go must be given
// (go_paths.h): absolute, and a certificate and its key from inside
// open_basedir, or else named under "refused".
void cairo_tls_options(php_stream *stream, int method, zval *out);

// Adds the authorities of php.ini (openssl.cafile, openssl.capath) to the
// options of a TLS client that name none, each on its own.
void cairo_tls_ini_roots(zval *out);

// Gives the context the peer's certificates where it asked for them
// (capture_peer_cert, capture_peer_cert_chain), once Go has connected the
// stream whose descriptor is fd.
void cairo_tls_capture(php_stream *stream, int fd);

#endif

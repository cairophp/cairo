#ifndef CAIRO_GO_PATHS_H
#define CAIRO_GO_PATHS_H

#include <stdbool.h>
#include <php.h>
#include "extension.h"

// The file names that PHP code gives and Go opens. Go opens a file on a
// goroutine, which has nothing of the PHP thread's: not the directory its
// code is in (chdir(), a classic script's own), which a thread-safe PHP
// keeps for each thread, and not open_basedir. So the PHP thread applies
// both before a name crosses, and Go is given an absolute name or none.

// The file names among the options of a TLS client, as Go's tlsOptions has
// them: cafile, capath, local_cert and local_pk become absolute by the
// directory this thread's PHP code is in, and local_cert and local_pk must
// be inside open_basedir, by ext/openssl's own steps for the two
// (php_openssl_set_local_cert(); it checks neither cafile nor capath, where
// a system's authorities are, and reads local_pk beside a local_cert
// alone). An option that cannot go is said under "refused", with why: Go
// then reads no file and makes no handshake. warns: PHP's own warning for a
// name outside open_basedir, as a stream of PHP's gives it.
void cairo_tls_paths(zval *options, bool warns);

// go_paths.go adds it to the SAPI module, for Cairo's own PHP code, which
// hands the names of its API to Go itself: cairo_tls_paths() for the options
// above (Cairo\Net\dial()), and cairo_go_file() for one file
// (Cairo\Net\listen(), Cairo\Grpc\Client).
extern const cairo_extension cairo_go_paths;

#endif

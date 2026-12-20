#ifndef CAIRO_COPIED_LAYOUTS_H
#define CAIRO_COPIED_LAYOUTS_H

#include <php.h>
#include <zend_llist.h>
#include <zend_smart_str.h>

// The fields that Cairo reads of three structs of PHP's extensions whose
// headers are not among those a static PHP installs (libxml's is, but needs
// libxml2's own): each is the start of the extension's struct, the same
// from PHP 8.3 to 8.6. Nothing here may be taken on trust: a field that
// moved would have Cairo read and write another, with no error.
// scripts/check-layouts.sh compiles scripts/php-layouts/check.c, which
// compares every field here with PHP's own header, and both build scripts
// run it for the PHP they build. A new field here needs its line there.

// ext/libxml/php_libxml.h: zend_libxml_globals.
typedef struct {
	zval stream_context;
	smart_str error_buffer;
	zend_llist *error_list;
} cairo_libxml_errors;

// ext/openssl/php_openssl.h: zend_openssl_globals.
typedef struct {
	void *errors;
	void *errors_mark;
} cairo_openssl_errors;

// ext/pdo_pgsql/php_pdo_pgsql_int.h: pdo_pgsql_db_handle (a PGconn *).
typedef struct {
	void *server;
} cairo_pgsql_handle;

#endif

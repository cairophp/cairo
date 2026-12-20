// Compares the struct fields that Cairo copied from PHP's extensions
// (internal/sapi/copied_layouts.h) with the headers of the PHP that is being
// built: scripts/check-layouts.sh compiles this file and nothing runs it. A
// field that sits elsewhere, or has another size, in this PHP stops the
// build here, where it would otherwise corrupt memory in a running server.

#include <stddef.h>

#include <php.h>
#include <ext/pdo/php_pdo_driver.h>

#include "copied_layouts.h"

#define SAME(copy, real, field) \
	_Static_assert(offsetof(copy, field) == offsetof(real, field) \
		&& sizeof(((copy *)0)->field) == sizeof(((real *)0)->field), \
		#real "." #field " is not where " #copy " has it: internal/sapi/copied_layouts.h")

// Each extension that this PHP was built with, and no other: a PHP without
// one has no globals of it for Cairo to read (globals_of() in last_errors.c,
// the driver's name in pdo_transactions.c).
#ifdef HAVE_LIBXML
#include <ext/libxml/php_libxml.h>
SAME(cairo_libxml_errors, zend_libxml_globals, stream_context);
SAME(cairo_libxml_errors, zend_libxml_globals, error_buffer);
SAME(cairo_libxml_errors, zend_libxml_globals, error_list);
#endif

#ifdef HAVE_OPENSSL_EXT
#include <ext/openssl/php_openssl.h>
SAME(cairo_openssl_errors, zend_openssl_globals, errors);
SAME(cairo_openssl_errors, zend_openssl_globals, errors_mark);
#endif

#ifdef HAVE_PDO_PGSQL
#include <ext/pdo_pgsql/php_pdo_pgsql_int.h>
SAME(cairo_pgsql_handle, pdo_pgsql_db_handle, server);
#endif

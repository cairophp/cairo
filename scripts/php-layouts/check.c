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

#ifdef HAVE_LIBXML
#include <libxml/xmlerror.h>
SAME(cairo_xml_error, xmlError, domain);
SAME(cairo_xml_error, xmlError, code);
SAME(cairo_xml_error, xmlError, message);
SAME(cairo_xml_error, xmlError, level);
SAME(cairo_xml_error, xmlError, file);
SAME(cairo_xml_error, xmlError, line);
SAME(cairo_xml_error, xmlError, str1);
SAME(cairo_xml_error, xmlError, str2);
SAME(cairo_xml_error, xmlError, str3);
SAME(cairo_xml_error, xmlError, int1);
SAME(cairo_xml_error, xmlError, int2);
SAME(cairo_xml_error, xmlError, ctxt);
SAME(cairo_xml_error, xmlError, node);
_Static_assert(sizeof(cairo_xml_error) == sizeof(xmlError), "xmlError has another size than cairo_xml_error: internal/sapi/copied_layouts.h");
#endif

// intl's header needs ICU's: where they are not there, intl is not built.
#if __has_include(<unicode/utypes.h>)
#include <ext/intl/php_intl.h>
SAME(cairo_intl_errors, zend_intl_globals, current_collator);
#if PHP_VERSION_ID >= 80600
SAME(cairo_intl_errors, zend_intl_globals, current_collator_error);
#endif
SAME(cairo_intl_errors, zend_intl_globals, default_locale);
SAME(cairo_intl_errors, zend_intl_globals, compare_func);
SAME(cairo_intl_errors, zend_intl_globals, grapheme_iterator);
SAME(cairo_intl_errors, zend_intl_globals, g_error);
SAME(cairo_intl_error, intl_error, code);
SAME(cairo_intl_error, intl_error, custom_error_message);
#if PHP_VERSION_ID < 80500
SAME(cairo_intl_error, intl_error, free_custom_error_message);
#endif
#endif

#if __has_include(<ext/mysqli/php_mysqli_structs.h>)
#include <ext/mysqli/php_mysqli_structs.h>
SAME(cairo_mysqli_errors, zend_mysqli_globals, error_no);
SAME(cairo_mysqli_errors, zend_mysqli_globals, error_msg);
#endif

#ifdef HAVE_SOCKETS
#include <ext/sockets/php_sockets.h>
SAME(cairo_errno_global, zend_sockets_globals, last_error);
#endif

#ifdef HAVE_POSIX
#include <ext/posix/php_posix.h>
SAME(cairo_errno_global, zend_posix_globals, last_error);
#endif

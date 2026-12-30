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
// one has no globals of it for Cairo to read (cairo_globals_of() in last_errors.c,
// the driver's name in pdo_transactions.c).
#ifdef HAVE_LIBXML
#include <ext/libxml/php_libxml.h>
SAME(cairo_libxml_globals, zend_libxml_globals, stream_context);
SAME(cairo_libxml_globals, zend_libxml_globals, error_buffer);
SAME(cairo_libxml_globals, zend_libxml_globals, error_list);
SAME(cairo_libxml_globals, zend_libxml_globals, entity_loader_callback);
SAME(cairo_libxml_globals, zend_libxml_globals, entity_loader_disabled);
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
#pragma message("check-layouts: xmlError (libxml2) compared")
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

// intl, mysqli, sockets and posix are compared whatever this PHP was built
// with: an app's image adds any of them later (docker-php-ext-install), and
// Cairo finds their globals then. A header that is missing stops the check.
#define SAME_TYPE(copy, real, field) \
	_Static_assert(__builtin_types_compatible_p(__typeof__(((copy *)0)->field), __typeof__(((real *)0)->field)), \
		#real "." #field " has another type than " #copy " has: internal/sapi/copied_layouts.h")

#if !__has_include(<unicode/utypes.h>)
#error "check-layouts: ICU's headers are needed to compare intl's globals (libicu-dev, or -I to them)"
#endif
#include <ext/intl/php_intl.h>
#pragma message("check-layouts: zend_intl_globals (intl) compared")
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
SAME_TYPE(cairo_intl_error, intl_error, custom_error_message);
#if PHP_VERSION_ID < 80500
SAME(cairo_intl_error, intl_error, free_custom_error_message);
#endif
_Static_assert(sizeof(cairo_intl_error) == sizeof(intl_error), "intl_error has another size than cairo_intl_error: internal/sapi/copied_layouts.h");

#include <ext/mysqli/php_mysqli_structs.h>
#pragma message("check-layouts: zend_mysqli_globals (mysqli) compared")
// Every field up to the two that Cairo reads, which sit elsewhere in 8.6.
SAME(cairo_mysqli_globals, zend_mysqli_globals, default_port);
SAME(cairo_mysqli_globals, zend_mysqli_globals, allow_persistent);
SAME(cairo_mysqli_globals, zend_mysqli_globals, allow_local_infile);
SAME(cairo_mysqli_globals, zend_mysqli_globals, default_host);
SAME(cairo_mysqli_globals, zend_mysqli_globals, default_user);
SAME(cairo_mysqli_globals, zend_mysqli_globals, default_pw);
SAME(cairo_mysqli_globals, zend_mysqli_globals, default_socket);
SAME(cairo_mysqli_globals, zend_mysqli_globals, local_infile_directory);
SAME(cairo_mysqli_globals, zend_mysqli_globals, num_links);
SAME(cairo_mysqli_globals, zend_mysqli_globals, max_links);
SAME(cairo_mysqli_globals, zend_mysqli_globals, num_active_persistent);
SAME(cairo_mysqli_globals, zend_mysqli_globals, num_inactive_persistent);
SAME(cairo_mysqli_globals, zend_mysqli_globals, max_persistent);
SAME(cairo_mysqli_globals, zend_mysqli_globals, error_no);
SAME(cairo_mysqli_globals, zend_mysqli_globals, error_msg);
SAME_TYPE(cairo_mysqli_globals, zend_mysqli_globals, error_msg);
SAME(cairo_mysqli_globals, zend_mysqli_globals, report_mode);

#include <ext/zlib/php_zlib.h>
#pragma message("check-layouts: zend_zlib_globals (zlib) compared")
SAME(cairo_zlib_globals, zend_zlib_globals, output_compression);
SAME(cairo_zlib_globals, zend_zlib_globals, output_compression_level);
SAME(cairo_zlib_globals, zend_zlib_globals, output_handler);
SAME(cairo_zlib_globals, zend_zlib_globals, ob_gzhandler);
SAME(cairo_zlib_globals, zend_zlib_globals, output_compression_default);
SAME(cairo_zlib_globals, zend_zlib_globals, handler_registered);
SAME(cairo_zlib_globals, zend_zlib_globals, compression_coding);

#ifndef HAVE_SOCKETS
#define HAVE_SOCKETS 1   // the header declares its globals only then
#endif
#include <ext/sockets/php_sockets.h>
#pragma message("check-layouts: zend_sockets_globals (sockets) compared")
SAME(cairo_errno_global, zend_sockets_globals, last_error);

#ifndef HAVE_POSIX
#define HAVE_POSIX 1
#endif
#include <ext/posix/php_posix.h>
#pragma message("check-layouts: zend_posix_globals (posix) compared")
SAME(cairo_errno_global, zend_posix_globals, last_error);

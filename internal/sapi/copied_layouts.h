#ifndef CAIRO_COPIED_LAYOUTS_H
#define CAIRO_COPIED_LAYOUTS_H

#include <php.h>
#include <zend_llist.h>
#include <zend_smart_str.h>

// The fields that Cairo reads of structs of PHP's extensions, and of one of
// libxml2's, whose headers a static PHP does not install, or does not with
// what they include (libxml's needs libxml2's own, intl's ICU's): each is
// the start of the struct, as each PHP from 8.3 to 8.6 has it. Nothing here
// may be taken on trust: a field that moved would have Cairo read and write
// another, with no error. scripts/check-layouts.sh compiles
// scripts/php-layouts/check.c, which compares every field here with PHP's
// own header and libxml2's, and the build scripts and the native image's
// build run it for the PHP they build. A new field here needs its line
// there.

// ext/libxml/php_libxml.h: zend_libxml_globals.
typedef struct {
	zval stream_context;
	smart_str error_buffer;
	zend_llist *error_list;
	zend_fcall_info_cache entity_loader_callback;
	bool entity_loader_disabled;
} cairo_libxml_globals;

// ext/openssl/php_openssl.h: zend_openssl_globals.
typedef struct {
	void *errors;
	void *errors_mark;
} cairo_openssl_errors;

// ext/pdo_pgsql/php_pdo_pgsql_int.h: pdo_pgsql_db_handle (a PGconn *).
typedef struct {
	void *server;
} cairo_pgsql_handle;

// ext/intl/php_intl.h: zend_intl_globals, up to its last error (g_error,
// an intl_error of ext/intl/intl_error.h). The message is a zend_string
// from PHP 8.5 on, and a char * before, freed only where the flag says.
typedef struct {
#if PHP_VERSION_ID >= 80500
	zend_string *custom_error_message;
	int code;   // UErrorCode
#else
	int code;
	int free_custom_error_message;
	char *custom_error_message;
#endif
} cairo_intl_error;

typedef struct {
	void *current_collator;
#if PHP_VERSION_ID >= 80600
	void *current_collator_error;
#endif
	char *default_locale;
	void *compare_func;
	void *grapheme_iterator;
	cairo_intl_error g_error;
} cairo_intl_errors;

// ext/mysqli/php_mysqli_structs.h: zend_mysqli_globals, up to the error of
// the last mysqli_connect() (error_no, and error_msg in request memory) and
// what mysqli_report() set.
typedef struct {
#if PHP_VERSION_ID >= 80600
	unsigned short default_port;
	bool allow_persistent;
	bool allow_local_infile;
	char *default_host;
	char *default_user;
	char *default_pw;
	char *default_socket;
	char *local_infile_directory;
	char *error_msg;
	zend_long num_links;
	zend_long max_links;
	zend_long num_active_persistent;
	zend_long num_inactive_persistent;
	zend_long max_persistent;
	zend_long error_no;
	zend_long report_mode;
#else
	zend_long num_links;
	zend_long max_links;
	zend_long num_active_persistent;
	zend_long num_inactive_persistent;
	zend_long max_persistent;
	bool allow_persistent;
	zend_ulong default_port;
	char *default_host;
	char *default_user;
	char *default_pw;
	char *default_socket;
	bool allow_local_infile;
	char *local_infile_directory;
	zend_long error_no;
	char *error_msg;
	zend_long report_mode;
#endif
} cairo_mysqli_globals;

// ext/zlib/php_zlib.h: zend_zlib_globals.
typedef struct {
	zend_long output_compression;
	zend_long output_compression_level;
	char *output_handler;
	void *ob_gzhandler;   // php_zlib_context
	zend_long output_compression_default;
	bool handler_registered;
	int compression_coding;
} cairo_zlib_globals;

// ext/sockets/php_sockets.h and ext/posix/php_posix.h: the last error of
// the thread's calls, an errno, first in both.
typedef struct {
	int last_error;
} cairo_errno_global;

// libxml2's libxml/xmlerror.h: xmlError, the library's last error of the
// thread (xmlGetLastError()), which libxml_get_last_error() reads on PHP
// 8.3, and from 8.4 on where internal errors are off.
typedef struct {
	int domain;
	int code;
	char *message;
	int level;
	char *file;
	int line;
	char *str1;
	char *str2;
	char *str3;
	int int1;
	int int2;
	void *ctxt;
	void *node;
} cairo_xml_error;

#endif

// What PHP's extensions keep once for the thread and a script sets for
// itself, for a request that runs one (code_state.c): libxml's switches,
// mysqli's reports, zlib's output handler, the seed of the random numbers,
// the headers of the last HTTP stream and the variables added to links.
// mbstring's is code_mbstring.c.
#ifndef CAIRO_CODE_EXTENSIONS_H
#define CAIRO_CODE_EXTENSIONS_H

#include <php.h>
#include <zend_llist.h>
#include <ext/random/php_random.h>
#include <ext/standard/url_scanner_ex.h>

typedef struct {
	zval server;                    // $_SERVER where PHP's C code reads it (cairo_cgi_env())
	zval streams;                   // libxml_set_streams_context()
	zend_llist *errors;             // libxml_use_internal_errors(): the errors, NULL when off
	void *on_error, *on_error_of;   // and what libxml2 calls for one
	zend_fcall_info_cache loader;   // libxml_set_external_entity_loader()
	bool loader_disabled;
	zend_long report;               // mysqli_report()
	void *gzip;                     // ob_gzhandler()'s, a php_zlib_context
	bool gzip_started;
	int gzip_coding;                // what the client accepts
	zval headers;                   // http_get_last_response_headers()
	url_adapt_state_ex_t added;     // output_add_rewrite_var()
	url_adapt_state_ex_t session;   // the session's id in links
	bool seeded;                    // by mt_srand() or srand(): random is the sequence
	php_random_status_state_mt19937 random;
} cairo_code_extensions;

// At module startup, before a thread copies the function table.
void cairo_code_extensions_startup(void);

// Exchanges what is set with what the extensions have.
void cairo_code_extensions_exchange(cairo_code_extensions *e);

// Makes it that of a script that starts: what the thread has for the
// switches, and nothing else.
void cairo_code_extensions_begin(cairo_code_extensions *e);

// The script's is in place: lets go of what holds values of it.
void cairo_code_extensions_drop_values(void);

// The script's is in place and its classes go next: lets go of the rest.
void cairo_code_extensions_end(void);

#endif

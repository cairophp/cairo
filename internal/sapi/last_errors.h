#ifndef CAIRO_LAST_ERRORS_H
#define CAIRO_LAST_ERRORS_H

#include <php.h>
#include <ext/json/php_json.h>
#include <ext/pcre/php_pcre.h>
#include <zend_llist.h>
#include <zend_smart_str.h>

// What PHP keeps for the thread of the last error of a call, which code reads
// right after the call: error_get_last(), json_last_error(),
// preg_last_error(), libxml_get_errors() and openssl_error_string(). A fiber
// that is made to give way takes its own along (timeslice.c), so the other
// fibers neither read it nor change it. Settings stay the thread's
// (libxml_use_internal_errors(), bcscale(), the time zone).
typedef struct {
	int type;
	uint32_t lineno;
	zend_string *message;
	zend_string *file;
#if PHP_VERSION_ID >= 80600
	php_json_error_details json;
#else
	php_json_error_code json;
#endif
	php_pcre_error_code pcre;
	bool xml;                // libxml keeps a list (internal errors are on)
	zend_llist xml_errors;   // its errors, moved out of the list
	smart_str xml_message;   // the message libxml is putting together
	void *ssl, *ssl_mark;    // openssl's errors and their mark (persistent)
} cairo_last_errors;

// Takes the thread's state into *into and leaves the thread with none.
void cairo_last_errors_take(cairo_last_errors *into);

// Gives the thread the state of *from again, in place of what it has.
void cairo_last_errors_give(cairo_last_errors *from);

#endif

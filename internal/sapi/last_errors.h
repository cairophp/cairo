#ifndef CAIRO_LAST_ERRORS_H
#define CAIRO_LAST_ERRORS_H

#include <php.h>
#include <ext/json/php_json.h>
#include <ext/pcre/php_pcre.h>

// What PHP keeps for the thread of the last error of a call, which code reads
// right after the call: error_get_last(), json_last_error(),
// preg_last_error(). A fiber that is made to give way takes its own along
// (timeslice.c), so the other fibers neither read it nor change it.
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
} cairo_last_errors;

// Takes the thread's state into *into and leaves the thread with none.
void cairo_last_errors_take(cairo_last_errors *into);

// Gives the thread the state of *from again, in place of what it has.
void cairo_last_errors_give(cairo_last_errors *from);

#endif

#ifndef CAIRO_LAST_ERRORS_H
#define CAIRO_LAST_ERRORS_H

#include <php.h>
#include <ext/date/php_date.h>
#include <ext/json/php_json.h>
#include <ext/pcre/php_pcre.h>
#include <zend_llist.h>
#include <zend_smart_str.h>
#include "extension.h"
#include "copied_layouts.h"

// What PHP keeps for the thread of the last error of a call, which code reads
// right after the call: error_get_last(), json_last_error(),
// preg_last_error(), libxml_get_errors() and libxml_get_last_error() (PHP's
// list, and libxml2's own last error of the thread),
// openssl_error_string(), intl_get_error_code(), mysqli_connect_errno(),
// socket_last_error(), posix_get_last_error() and DateTime::getLastErrors().
// A fiber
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
	void *xml_last;          // a copy of libxml2's own (libc memory), or NULL
	cairo_intl_error intl;   // intl's last error (its message in request memory)
	zend_long mysqli_errno;  // the error of mysqli's last connect
	char *mysqli_message;    // (request memory)
	int sockets_errno;       // socket_last_error()
	int posix_errno;         // posix_get_last_error()
	timelib_error_container *date;   // DateTime::getLastErrors() (request memory)
} cairo_last_errors;

// Takes the thread's state and leaves the thread with none. The state is
// the thread's to keep until cairo_last_errors_end(): on its list, and not
// on the stack of the fiber that waits, which is gone when a fatal error
// ends the thread's PHP under it. NULL when there is no memory for it, with
// the thread's state as it was.
cairo_last_errors *cairo_last_errors_take(void);

// The fiber that took own goes on (back): the thread gets the state again,
// in place of what it has. Or it is being destroyed, and what the thread
// has is that of the code that runs now: own is let go of.
void cairo_last_errors_end(cairo_last_errors *own, bool back);

// As the thread's PHP request shuts down: lets go of the states whose
// fibers never went on. What they hold outside the request's memory
// (openssl's errors, libxml's strings) would stay with the process.
void cairo_last_errors_shutdown(void);

// Each request's own, which the core moves at a switch between fibers of
// two requests (cairo_request_keeps, fiber_local.c).
extern const cairo_request_keeps cairo_last_errors_state;

// cairo_last_errors_forget(): the state cleared, for an offload job.
PHP_FUNCTION(cairo_last_errors_forget);

#endif

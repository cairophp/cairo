#ifndef CAIRO_LAST_ERRORS_H
#define CAIRO_LAST_ERRORS_H

#include <php.h>
#include "extension.h"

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
// Its fields are last_errors.c's.
typedef struct cairo_last_errors cairo_last_errors;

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

// The globals of the extension name on this thread, at least size bytes, or
// NULL where PHP was built without it (copied_layouts.h).
void *cairo_globals_of(const char *name, size_t size);

// Each request's own, which the core moves at a switch between fibers of
// two requests (cairo_request_keeps, fiber_local.c).
extern const cairo_request_keeps cairo_last_errors_state;

// cairo_last_errors_forget(): the state cleared, for an offload job.
PHP_FUNCTION(cairo_last_errors_forget);

#endif

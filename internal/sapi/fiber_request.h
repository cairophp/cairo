#ifndef CAIRO_FIBER_REQUEST_H
#define CAIRO_FIBER_REQUEST_H

#include <stdbool.h>

#include <php.h>

#include "extension.h"

// What PHP keeps once for a thread and code written for PHP-FPM takes for
// its request's: the superglobals, the status and the headers that header()
// sets, the body that php://input reads and the page that echo writes. In
// fiber mode a thread's requests run side by side, so each has its own.
//
// They are where PHP has them (the globals' table, SG(sapi_headers)), so PHP
// code and extensions find them with nothing in between. A request's are
// exchanged with the thread's own when it begins (cairo_request_begin(),
// from Superglobals::begin()), and at a switch between fibers of two
// requests the core moves them as it moves a call's last error
// (cairo_request_keeps): values and a struct change places, nothing is
// copied, and no step of it can fail but the one that puts a superglobal
// back which the app unset. With them goes what filter_input() reads
// (filter_input.h).
//
// The app's tasks have their request's. The program's own code (`cairo
// run`) and code between two requests have the thread's own, as before.
extern const cairo_extension cairo_fiber_request;

// Whether a request's own are in place.
bool cairo_request_begun(void);

// Whether what the running code writes is the page of its request: the
// handler's own fiber, or one that the app made under it (new Fiber), until
// the handler has returned. What a task writes (go(), async()) goes to the
// server's output, as what a handler wrote beside the Response it returned
// does.
bool cairo_request_takes_output(void);

// Whether header() or http_response_code() was used for the answer that
// PHP's own state is of.
bool cairo_request_set_head(void);

// A request's superglobals are built where its code first uses one
// (superglobals.h). Whether that has not been so far, and the first use:
// what runs PHP code, and can leave an exception.
#define CAIRO_SUPERGLOBALS 6
extern const char *const cairo_superglobal_names[CAIRO_SUPERGLOBALS];
bool cairo_request_waits_for_use(void);
void cairo_request_superglobals(void);

#endif

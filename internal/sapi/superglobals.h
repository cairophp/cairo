#ifndef CAIRO_SUPERGLOBALS_H
#define CAIRO_SUPERGLOBALS_H

#include "extension.h"

// The first use of a request's superglobals in fiber mode. Building them is
// most of what they cost a request (its query, its cookies, $_SERVER with
// every header), and a handler that takes the Request reads none of them, so
// a request begins with none (fiber_request.c) and has them built where its
// code first mentions one.
//
// PHP has no hook for that: code reads a superglobal straight from the table
// of globals. So where a file mentions one, the compiler writes
//
//     $GLOBALS[\cairo_superglobal('_GET')]
//
// for $_GET. PHP compiles the two to the same opcode, for a read, a write, a
// reference, isset() and unset(); all that is added is the call, which
// returns the name, and builds the request's superglobals first when that has
// not been done. $GLOBALS with a key that is known only as the code runs is
// written the same way, and $GLOBALS as a whole as
// (\cairo_superglobal() ?: $GLOBALS).
//
// C code that reads one asks PHP for it first (zend_is_auto_global()), which
// builds them too, and what reads without asking calls
// cairo_request_superglobals() (fiber_request.h): PHP's session functions and
// filter_input().
extern const cairo_extension cairo_superglobals;

// The thread's requests have superglobals of their own from here on: a
// question for one through zend_is_auto_global() is a first use. Called as
// each request begins.
void cairo_superglobals_watch(void);

#endif

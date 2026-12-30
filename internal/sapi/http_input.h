#ifndef CAIRO_HTTP_INPUT_H
#define CAIRO_HTTP_INPUT_H

#include <php.h>

#include "extension.h"

// What php://input reads. A script of classic mode (Cairo\Internal\Scripts)
// has a PHP request of its own, which its body is given to
// (cairo_http_input()), so PHP's own php://input finds it. A handler has
// none: there the running request's body is named here, and PHP's php://
// wrapper has one in front of it that opens php://input on that. It is the
// string that Request::body() returns, and empty where that is: for a form
// with files, as in PHP, and on a route with streamBody().
extern const cairo_extension cairo_http_input;

// Puts another request's body in place, a string or IS_UNDEF for none, and
// the one that was there into *other (fiber_request.c).
void cairo_http_body_exchange(zval *other);

// The request of an isolated thread is over.
void cairo_http_body_end(void);

#endif

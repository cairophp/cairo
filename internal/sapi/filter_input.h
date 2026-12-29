#ifndef CAIRO_FILTER_INPUT_H
#define CAIRO_FILTER_INPUT_H

#include <stdbool.h>

#include <php.h>

#include "extension.h"

// filter_input(), filter_input_array() and filter_has_var() read copies of
// a request's input that PHP's filter extension takes while PHP reads the
// input. Where Cairo's PHP builds the superglobals (fiber and isolated mode,
// a declared classic route) PHP read nothing, and those functions found
// nothing. There they read the request's arrays as it began, which
// Superglobals names here, with the filter extension's own code
// (filter_var(), filter_var_array()).
//
// A script that PHP read the input of itself (classic mode with no
// routes) has all but $_SERVER there: that one is read from PHP's own array.
//
// In fiber mode the arrays are each request's, and change places with the
// thread's as the request's superglobals do (fiber_request.c). A call that
// waits in the middle (a callback of FILTER_CALLBACK) holds the array that
// it reads. Handing the arrays to the filter extension, for its functions to
// read, was how isolated mode did it: its copies are the thread's, and where
// PHP is a library of its own nothing outside can reach them to move them.
extern const cairo_extension cairo_filter_input;

// A request of an isolated thread has ended.
void cairo_filter_input_end(void);

// Puts one request's $_GET, $_POST, $_COOKIE and $_SERVER, as it began, in
// place, and those that were there into arrays.
enum { CAIRO_INPUT_KINDS = 4 };
void cairo_filter_input_exchange(zval arrays[CAIRO_INPUT_KINDS]);

#endif

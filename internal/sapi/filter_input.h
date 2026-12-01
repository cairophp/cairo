#ifndef CAIRO_FILTER_INPUT_H
#define CAIRO_FILTER_INPUT_H

#include "extension.h"

// filter_input(), filter_input_array() and filter_has_var() read copies of
// a request's input that PHP's filter extension takes while PHP reads the
// input. Where Cairo's PHP builds the superglobals (isolated mode, a
// declared classic route) PHP read nothing, and those functions found
// nothing. Superglobals::fill() names the request's arrays here, and the
// first of the three functions a request calls hands them to the filter
// extension, so a request that calls none pays for one function call.
//
// A script that PHP read the input of itself (classic mode with no
// routes) has all but $_SERVER there: that one is handed over the same
// way, from PHP's own array.
//
// Fiber mode has none of this: the copies are the thread's, as the
// superglobals are.
extern const cairo_extension cairo_filter_input;

// A request of an isolated thread has ended: the copies are the filter
// extension's to free, as it frees them when a PHP request ends.
void cairo_filter_input_end(void);

#endif

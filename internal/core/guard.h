#ifndef CAIRO_GUARD_H
#define CAIRO_GUARD_H

#include <php.h>

// The guard around the code of a request (a handler, a task): what unwinds
// it as exit() does, the hard stop at the deadline (cairo.c) and exit()
// itself, ends there, and the PHP thread goes on. PHP runs one request in a
// process and may end with it; a thread here has others.
//
// In the program's own code (`cairo run`: its file, a task of it) and in a
// script of `cairo php`, exit() is the end of the program, as in PHP.
PHP_FUNCTION(cairo_guard);

// Module startup: adds cairo_guard().
zend_result cairo_guard_startup(void);

#endif

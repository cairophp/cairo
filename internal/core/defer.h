#ifndef CAIRO_DEFER_H
#define CAIRO_DEFER_H

#include <php.h>

// Cairo\defer(): a call that runs when the function it is written in ends
// (defer.c, php/defer.php).

// At module startup: from now on PHP hands every file it compiles to
// defer.c, which gives each function that defers a variable for its calls.
void cairo_defer_startup(void);

// cairo_run_deferred(?Cairo\Internal\Deferred $calls): runs the calls, the
// last first, each whatever became of the others, and only once.
PHP_FUNCTION(cairo_run_deferred);

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_run_deferred, 0, 0, 1)
	ZEND_ARG_INFO(0, calls)
ZEND_END_ARG_INFO()

#endif

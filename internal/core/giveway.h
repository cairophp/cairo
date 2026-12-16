#ifndef CAIRO_GIVEWAY_H
#define CAIRO_GIVEWAY_H

#include <php.h>

// The turn of a fiber begins: the scheduler's loop switches to it
// (cairo_fiber_switch() in cairo.c). What giveway.c knows of a turn, for
// cairo_fiber_may_give_way() and cairo_fiber_keeps_turn() (extension.h),
// starts anew.
void cairo_giveway_turn(void);

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_keep_turn, 0, 0, 0)
ZEND_END_ARG_INFO()

PHP_FUNCTION(cairo_keep_turn);

#endif

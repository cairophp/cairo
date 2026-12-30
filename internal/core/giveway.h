#ifndef CAIRO_GIVEWAY_H
#define CAIRO_GIVEWAY_H

#include <php.h>

// The turn of a fiber begins: the scheduler's loop switches to it
// (cairo_fiber_switch() in cairo.c). What giveway.c knows of a turn, for
// cairo_fiber_may_give_way() and cairo_fiber_keeps_turn() (extension.h),
// starts anew.
void cairo_giveway_turn(void);

// Whether the VM's stack ends with the frame of top, or of the call that top
// is preparing: false inside C code whose call of a PHP function returns.
bool cairo_stack_settled(const zend_execute_data *top);

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_keep_turn, 0, 0, 0)
ZEND_END_ARG_INFO()

PHP_FUNCTION(cairo_keep_turn);

#endif

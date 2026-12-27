#ifndef CAIRO_SELECT_H
#define CAIRO_SELECT_H

#include <php.h>

// Cairo\select() (select.c): the first of several receives and sends that
// can go. All of it is C but the two things a fiber of a request never
// meets: the thread's own stack, where a classic request waits in a task,
// and the code outside every request, which cannot wait. The cases are
// checked and tried, and a select() that must wait parks its fiber once for
// all of them, under its context, with a wait on each channel (the node of
// channel_waits.h): the first channel that has something for one of them
// takes the whole select(), and the others pass its cases over. Written in
// PHP, a select() that waited was a Waiter object, three method calls for
// each case and Waits::park() around the one C function that parks.

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_select, 0, 0, 2)
	ZEND_ARG_INFO(0, cases)
	ZEND_ARG_INFO(0, timeout)
ZEND_END_ARG_INFO()

PHP_FUNCTION(cairo_select);

#endif

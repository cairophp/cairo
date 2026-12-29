#ifndef CAIRO_PARKED_H
#define CAIRO_PARKED_H

#include <stdint.h>

#include <php.h>

#include "deadlock.h"

// The fibers that wait on their PHP thread (parked.c): in a sleep, in
// select(), on a socket, for an offload job. A parked fiber runs again when
// its time is up, when cairo_wake() names its wait, or when PHP ends the
// context it waits under (Waits in waits.php, which decides all that; this
// keeps the fibers and their timers). A fiber that has more to run can give
// way to the others the same way (cairo_give_way()): it is parked until the
// thread has nothing else to run. The PHP functions are included once,
// by cairo.c, for its function table.

// Wakes the fibers of the calling thread whose time is up at now, a reading
// of the monotonic clock, and returns how long until the next one's is, in
// nanoseconds; below 0 with no timer set. The loop gives the reading that it
// has taken for its own turn, so a turn reads the clock once for both.
int64_t cairo_parked_tick(int64_t now);

// What cairo_park() does, for a wait that begins in C: parks the running
// fiber as wait id under context of request, until cairo_parked_wake(id) or
// the monotonic clock is at at. kind is what it waits in (a constant of
// Waits). waited says what it waits for where only another task can end the
// wait, for as long as the fiber is parked, and is NULL for every other wait
// (deadlock.h). Returns once the fiber runs again; with an exception thrown
// when there is no fiber to park.
void cairo_park_fiber(zend_long id, zend_object *context, zend_long request, int64_t at, int kind, const cairo_waited *waited);

// The wait of the running fiber for task to end (await()), which a fiber of
// request, bound to context, makes: it goes on when something resumes it,
// with *ret what that is, and neither its time nor the end of a context
// wakes it. It is known here for cairo_parked_look() alone. With an exception
// thrown where the fiber may not suspend.
void cairo_park_joined(zend_object *task, zend_object *context, zend_long request, zval *ret);

// Looks for a request whose tasks are all asleep with nothing left that
// could wake one, and ends it (deadlock.h). The loop asks at each turn, with
// its reading of the clock, and is told in how many nanoseconds to ask
// again at the latest; below 0 when no wait has to be looked at.
int64_t cairo_parked_look(int64_t now);

// Ends wait id of the calling thread if it still goes on: its fiber runs at
// the loop's next turn.
void cairo_parked_wake(zend_long id);

// Whether a fiber of the calling thread gave way (cairo_give_way()) and has
// not run again: the thread does not sleep meanwhile. And what its loop calls
// when it has found nothing else to run: the first of them runs at the
// loop's next turn.
bool cairo_parked_behind(void);
void cairo_parked_go_on(void);

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_park, 0, 0, 5)
	ZEND_ARG_INFO(0, id)
	ZEND_ARG_INFO(0, context)
	ZEND_ARG_INFO(0, request)
	ZEND_ARG_INFO(0, at)
	ZEND_ARG_INFO(0, kind)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_give_way, 0, 0, 4)
	ZEND_ARG_INFO(0, id)
	ZEND_ARG_INFO(0, context)
	ZEND_ARG_INFO(0, request)
	ZEND_ARG_INFO(0, at)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_wake, 0, 0, 1)
	ZEND_ARG_INFO(0, id)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_parked, 0, 0, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_parked_under, 0, 0, 1)
	ZEND_ARG_INFO(0, request)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_parked_beside, 0, 0, 1)
	ZEND_ARG_INFO(0, request)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_parked_by, 0, 0, 2)
	ZEND_ARG_INFO(0, fiber)
	ZEND_ARG_INFO(0, request)
ZEND_END_ARG_INFO()

PHP_FUNCTION(cairo_park);
PHP_FUNCTION(cairo_give_way);
PHP_FUNCTION(cairo_wake);
PHP_FUNCTION(cairo_parked);
PHP_FUNCTION(cairo_parked_under);
PHP_FUNCTION(cairo_parked_by);
PHP_FUNCTION(cairo_parked_beside);

// At request shutdown, once the stacks of the fibers are freed: forgets the
// waits, which were on them, and frees the tables and the timers. A wait
// after that makes new ones, which the module's shutdown ends by calling
// this again.
void cairo_parked_shutdown(void);

#endif

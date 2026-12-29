#ifndef CAIRO_UNDER_H
#define CAIRO_UNDER_H

#include <stdbool.h>
#include <stdint.h>

#include <php.h>

// The context that a wait which begins in C is under (under.c): a
// channel's recv() and send(), and a sleep. A wait is PHP's to decide
// (Waits in waits.php), and what it asks a Cairo\Context for is a PHP call
// each: for the plain case, a fiber of a request under a context that has
// not ended, C reads the context's properties itself and parks the fiber.
// Whatever is not that case stays PHP's.

// What a wait is under: borrowed, for the length of the wait. The fiber
// holds its context for as long as it runs under it.
typedef struct {
	zend_object *context;
	zend_long request;
	int64_t until;  // the context's deadline on the clock of hrtime(); INT64_MAX with none
} cairo_under;

enum {
	CAIRO_UNDER_PARK,       // a fiber of a request: it parks under *u
	CAIRO_UNDER_ELSEWHERE,  // PHP decides: the thread's own stack, code outside every request, another class's object
	CAIRO_UNDER_ENDED,      // the context has ended, and its exception is thrown
};

// How the running code can wait under context, which may be NULL.
int cairo_under_of(zend_object *context, cairo_under *u);

// After a wait under *u: whether its context has ended meanwhile, with its
// exception thrown then (Waits::exceptionOf()).
bool cairo_under_ended(const cairo_under *u);

// The same with nothing thrown, for a wait that has something to look at
// before its context's exception goes on.
bool cairo_under_has_ended(const cairo_under *u);

// The clock that a wait's time is on, hrtime()'s, in nanoseconds, and the
// deadline of a context on it: INT64_MAX with none, and for an object that
// is no Cairo\Context.
int64_t cairo_under_now(void);
int64_t cairo_under_deadline(zend_object *context);

// The context that context was derived from: NULL for one that has none,
// and for an object that is no Cairo\Context.
zend_object *cairo_under_above(zend_object *context);

// The request that context is of: 0 for none, and for an object that is no
// Cairo\Context.
zend_long cairo_under_request(zend_object *context);

// Whether context goes on when the one it was derived from ends
// (Context::withoutCancel()).
bool cairo_under_detached(zend_object *context);

// Throws what a wait under context throws when it has ended: false, with
// nothing thrown, when it has not.
bool cairo_under_throw_ended(zend_object *context);

// The id of a wait that begins in C, which no other wait of the thread
// has: far above the ids that Waits gives out (Waits::$lastId).
zend_long cairo_under_wait_id(void);

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_sleep, 0, 0, 1)
	ZEND_ARG_INFO(0, seconds)
ZEND_END_ARG_INFO()

PHP_FUNCTION(cairo_sleep);

#endif

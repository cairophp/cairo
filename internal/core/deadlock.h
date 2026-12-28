#ifndef CAIRO_DEADLOCK_H
#define CAIRO_DEADLOCK_H

#include <stdbool.h>
#include <stdint.h>

#include <php.h>
#include <zend_fibers.h>

// Go's "all goroutines are asleep", for a request (deadlock.c): every task
// of it waits for another one, on a channel, a lock, a wait group or in
// await(), and nothing else in the process has what one of them waits for.
// Such a request would sleep until its deadline, or for ever with none. It is
// ended with Cairo\Context\Deadlock instead, which every wait of it throws,
// and the log says where each task slept.

// What a wait waits for, where only another task can end it: what the code
// that parks the fiber (cairo_park_fiber()) says, in its own frame. on()
// tells the look of each thing with cairo_deadlock_on(), and of what else
// its C code holds a count of with cairo_deadlock_holds().
typedef struct cairo_look cairo_look;
typedef struct {
	void (*on)(cairo_look *look, void *wait);
	void *wait;
} cairo_waited;

// The wait can be ended through thing: whoever has it can wake the fiber.
void cairo_deadlock_on(cairo_look *look, zend_object *thing);

// The C code of the wait holds a count of value, which no table of PHP's
// tells of.
void cairo_deadlock_holds(cairo_look *look, const zval *value);
void cairo_deadlock_holds_object(cairo_look *look, zend_object *object);

// The end of the task whose context is holder gives thing back to those that
// wait for it, whoever has a reference to it by then: a lock that the task
// holds.
void cairo_deadlock_given_back(cairo_look *look, zend_object *thing, zend_object *holder);

// on() of a wait for one object that its C code holds no count of: a
// channel's, a lock's.
void cairo_deadlock_on_object(cairo_look *look, void *object);

// A fiber that waits for a task, the context it waits under and what for.
typedef struct {
	zend_fiber *fiber;
	zend_object *context;
	const cairo_waited *waited;
	zend_object *task;  // the one it waits for in await(), NULL in any other wait
} cairo_asleep;

// Until when a wait under context goes on that has no limit of its own: its
// request's deadline. One under a nearer limit (withTimeout()) ends by itself,
// as its code asked.
int64_t cairo_deadlock_limit(zend_object *context);

// Ends the waits of request with an error where nothing can wake one of its
// fibers any more, and says whether it did. All of its fibers sleep, and are
// the `count` that are given. What it does is certain: see deadlock.c.
bool cairo_deadlock(zend_long request, const cairo_asleep *fibers, size_t count);

#endif

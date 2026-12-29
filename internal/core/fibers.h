#ifndef CAIRO_FIBERS_H
#define CAIRO_FIBERS_H

#include <php.h>
#include <zend_fibers.h>

#include "fiber_data.h"

// The fibers of a PHP thread, as its scheduler keeps them (fibers.c): the
// context each one runs under, the idle ones that wait for their next job,
// and the queue of those to resume. scheduler.php decides what runs; this
// is where it switches. The PHP functions are included once, by cairo.c,
// for its function table.

// Resumes fiber, which must be suspended, with value (NULL: null), as
// Fiber::resume() does. *ret is what the fiber suspends with or null; an
// exception that the fiber throws is the caller's (EG(exception)).
void cairo_fiber_resume(zend_fiber *fiber, zval *value, zval *ret);

// Whether the code that runs may switch fibers; throws FiberError when it
// may not, as in a signal handler of pcntl's.
bool cairo_fiber_may_switch(void);

// Whether the code that runs is a fiber that may suspend; throws FiberError
// when it is not: outside of a fiber, in one that is being destroyed, or
// where no fiber may switch.
bool cairo_fiber_may_suspend(void);

// Suspends the running fiber, as Fiber::suspend() does, and returns when
// it is resumed, with *ret what it is resumed with. FAILURE with an
// exception: what it is resumed with, or that it may not suspend
// (cairo_fiber_may_suspend(), which is all that fails before the switch).
zend_result cairo_fiber_suspend(zval *ret);

// The switch alone, for a caller that asked cairo_fiber_may_suspend() and
// has run no PHP code since: a wait asks before it notes anything on the
// thread, and asking again here was a tenth of what a wait on a channel
// costs. An exception that the fiber is resumed with is left in
// EG(exception).
//
// The switch goes to whoever resumed the fiber, or, where that was the
// thread's loop (cairo_run_ready()) and another fiber is ready, straight to
// that one, as if the loop had resumed it: one switch where the way through
// PHP's main context is two.
void cairo_fiber_suspend_asked(zval *ret);

// The thread's loop goes on to fiber `to`: its turn begins. Called before
// the switch, from PHP's main context (the switch observer of cairo.c) or
// from the fiber that hands the thread on.
void cairo_fiber_turn(zend_fiber_context *to);

// The Cairo\Context of the code that runs, as Context::current() has it:
// the one its fiber is bound to, or the one that Context::run() has named
// there for a while. NULL for code that is bound to none. No reference is
// taken: the fiber, or run()'s frame, holds it while that code runs.
zend_object *cairo_fiber_current(void);

// Whether ctx is a fiber that the scheduler runs under a context, not one
// that the app made itself (new Fiber), nor PHP's main context in fiber mode.
bool cairo_fiber_bound(const zend_fiber_context *ctx);

// The fiber whose request the running code belongs to: the one that runs,
// when the scheduler runs it under a context, and PHP's main context for
// the thread's own stack. A fiber that the app made itself (new Fiber) is
// bound to no request: its code belongs to whoever resumed it, as that of a
// function it called would, and so does that one's deadline.
zend_fiber_context *cairo_fiber_owner(void);

// The Cairo\Context that the fiber of cairo_fiber_owner() is bound to,
// which ends with the task that runs (Context::own()): the request's, or
// its task's, whatever Context::run() has named since. NULL for code that
// is bound to none. No reference is taken.
zend_object *cairo_fiber_own(void);

// The same for ctx, which need not run: at a fiber switch, the fiber that
// is switched to (PHP has named its caller by then).
zend_fiber_context *cairo_fiber_owner_of(zend_fiber_context *ctx);

// Queues fiber, which is suspended, for cairo_run_ready() to resume; and
// how many fibers are queued.
void cairo_fibers_queue(zend_fiber *fiber);
uint32_t cairo_fibers_queued(void);

// Ends the idle fibers that the thread did not need lately (see
// CAIRO_IDLE_PERIOD in fibers.c), from the thread's loop and outside every
// fiber. Returns in how many nanoseconds it has more to do, which is the
// longest the thread may sleep, or -1.
int64_t cairo_fibers_trim(int64_t now);

// PHP destroys the fiber that d is of: the context it was bound to
// (d->context) is released at the next call of a PHP function of this file.
// True when it was bound to one: d is this file's then, which frees it with
// cairo_fiber_data_free() once the context is released.
bool cairo_fiber_context_destroyed(cairo_fiber_data *d);

// At module startup.
void cairo_fibers_startup(void);

// At request shutdown, after the destructors: frees the stacks of the
// fibers that a fatal error left suspended, and otherwise what the lists
// of the thread's fibers hold.
void cairo_fibers_shutdown(void);

// After request shutdown: what is still kept for fibers that ended is
// dropped. The lists of the thread's fibers were the request's memory, and
// the layer forgets them for the thread's next PHP request.
void cairo_fibers_request_end(void);

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_fiber_context, 0, 0, 0)
	ZEND_ARG_INFO(0, owner)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_fiber_bind, 0, 0, 3)
	ZEND_ARG_INFO(0, fiber)
	ZEND_ARG_INFO(0, context)
	ZEND_ARG_INFO(0, request)
	ZEND_ARG_INFO(0, deadline)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_fiber_reuse, 0, 0, 3)
	ZEND_ARG_INFO(0, context)
	ZEND_ARG_INFO(0, request)
	ZEND_ARG_INFO(0, job)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_fiber_idle, 0, 0, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_suspend, 0, 0, 0)
	ZEND_ARG_INFO(0, task)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_ready, 0, 0, 1)
	ZEND_ARG_INFO(0, fiber)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_run_ready, 0, 0, 1)
	ZEND_ARG_INFO(0, max)
ZEND_END_ARG_INFO()

PHP_FUNCTION(cairo_fiber_context);
PHP_FUNCTION(cairo_fiber_bind);
PHP_FUNCTION(cairo_fiber_reuse);
PHP_FUNCTION(cairo_fiber_idle);
PHP_FUNCTION(cairo_suspend);
PHP_FUNCTION(cairo_fiber_alone);
PHP_FUNCTION(cairo_ready);
PHP_FUNCTION(cairo_run_ready);

#endif

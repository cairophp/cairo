// Output buffers of a fiber's own. See fiber_output.h.

#include <stdlib.h>
#include <php.h>
#include <main/php_output.h>
#include <zend_extensions.h>
#include <zend_fibers.h>
#include <zend_observer.h>

#include "extension.h"
#include "fiber_data.h"
#include "fiber_output.h"
#include "fibers.h"
#include "request_memory.h"
#include "own.h"

// The buffers of a fiber that does not run: PHP's stack of output handlers
// as the fiber left it. The handlers are the memory of the thread's PHP
// request; this is libc's, as fiber_data.c's: it is made in a fiber switch,
// where an allocation that passed memory_limit could not raise its error,
// and on the switch out of a fiber that has ended would end the process.
typedef struct buffers buffers;
LIBC_SLOT(buffers, buffers_slot);
struct buffers {
	zend_stack handlers;
	php_output_handler *active;
	php_output_handler *running;
	buffers_slot next;  // among the orphans
};

// A fiber's buffers wait in what Cairo keeps for it while it does not run
// (`output` of its cairo_fiber_data): NULL when it left none open.
REQUEST_FLAG(apart);                        // cairo_fiber_buffers() was called
REQUEST_PTR(zend_fiber_context *, owner);   // whose buffers PHP has now: the scheduler's fiber that ran last, or PHP's main context
static __thread buffers_slot orphans;       // of fibers that ended with buffers open

// The buffers that a fiber left open, out of what Cairo keeps for it.
static buffers *left_by(cairo_fiber_data *d)
{
	buffers *b = d->output;
	d->output = NULL;
	return b;
}
// unsafe: `output` of a fiber's data is written in this file alone, with
// buffers that their maker gave it (libc_give()), and taken out through
// this function alone, which empties it. Elsewhere it is only asked whether
// it is NULL.
MAKES_LIBC_ONE(left_by);

// The fiber that leaves has buffers open: they wait in what Cairo keeps for
// it, or among the orphans when it has ended. Out of line, as taken() is:
// few switches have a buffer to move, and none of them pays for these.
static zend_never_inline void left_open(zend_fiber_context *of)
{
	OWN_LIBC_ONE(buffers, left);
	if (!libc_one(left)) {
		abort();
	}
	libc_at(left).handlers = OG(handlers);
	libc_at(left).active = OG(active);
	libc_at(left).running = OG(running);
	zend_stack_init(&OG(handlers), sizeof(php_output_handler *));
	OG(active) = OG(running) = NULL;
	cairo_fiber_data *d = of->status == ZEND_FIBER_STATUS_DEAD ? NULL : cairo_fiber_data_for(of);
	if (d == NULL || d->output != NULL) {
		libc_move(libc_at(left).next, orphans);
		libc_keep(orphans, left);
	} else {
		libc_give(d->output, left);
	}
}

// The fiber that comes in left buffers open: PHP has them again.
static zend_never_inline void taken(cairo_fiber_data *d)
{
	OWN_LIBC_ONE(buffers, back);
	libc_one_new(back, left_by, d);
	zend_stack_destroy(&OG(handlers));  // empty: the fiber that left had none open
	OG(handlers) = libc_at(back).handlers;
	OG(active) = libc_at(back).active;
	OG(running) = libc_at(back).running;
}

// A switch to the fiber whose buffers PHP has costs two comparisons here,
// and one to a fiber with none open three.
static void output_switch(zend_fiber_context *from, zend_fiber_context *to)
{
	(void)from;
	if (!apart || to == owner) {
		return;
	}
	// A fiber that the app made itself (new Fiber) writes into the buffers
	// of the code that resumed it, as a function it called would. Those are
	// not always the ones PHP has: a task that the fiber started ran in
	// between, with its own.
	if (to != EG(main_fiber_context) && !cairo_fiber_bound(to)) {
		to = cairo_fiber_owner_of(to);
		if (to == NULL || to == owner || (to != EG(main_fiber_context) && !cairo_fiber_bound(to))) {
			return;
		}
	}
	if (UNEXPECTED(OG(active) != NULL)) {
		left_open(owner);
	}
	owner = to;
	cairo_fiber_data *d = cairo_fiber_data_of(to);
	if (d != NULL && UNEXPECTED(d->output != NULL)) {
		taken(d);
	}
}

PHP_FUNCTION(cairo_fiber_buffers)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (cairo_loop_reached()) {
		return;
	}
	apart = true;
	owner = EG(current_fiber_context);
	if (!cairo_command_line()) {
		cairo_request_memory_begin();
	}
}

// Frees the handlers of a stack that nobody will close, without calling
// them: a handler is PHP code, which could throw or wait where no code of
// its request runs any more.
static void drop(zend_stack *handlers)
{
	php_output_handler **top;
	while ((top = zend_stack_top(handlers)) != NULL) {
		php_output_handler *handler = *top;
		zend_stack_del_top(handlers);
		php_output_handler_free(&handler);
	}
}

PHP_FUNCTION(cairo_output_drop)
{
	zend_long level;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(level)
	ZEND_PARSE_PARAMETERS_END();
	php_output_handler **top;
	while (zend_stack_count(&OG(handlers)) > level && (top = zend_stack_top(&OG(handlers))) != NULL) {
		php_output_handler *handler = *top;
		zend_stack_del_top(&OG(handlers));
		php_output_handler_free(&handler);
	}
	top = zend_stack_top(&OG(handlers));
	OG(active) = top != NULL ? *top : NULL;
	OG(running) = NULL;
}

// Whether h only holds what is written, as ob_start() with no callback does.
static bool plain(const php_output_handler *h)
{
	return zend_string_equals_literal(h->name, "default output handler");
}

PHP_FUNCTION(cairo_output_end)
{
	zend_long level;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(level)
	ZEND_PARSE_PARAMETERS_END();
	RETVAL_EMPTY_STRING();
	while (php_output_get_level() > level && EG(exception) == NULL) {
		// PHP ends such a buffer with its request, whatever ob_start() was told.
		OG(active)->flags |= PHP_OUTPUT_HANDLER_REMOVABLE;
		if (php_output_get_level() == level + 1 && plain(OG(active))) {
			php_output_get_contents(return_value);
			php_output_discard();
			return;
		}
		if (php_output_end() == FAILURE) {
			return;
		}
	}
}

void cairo_fiber_output_to_thread(void)
{
	if (apart && OG(active) != NULL) {
		left_open(EG(main_fiber_context));
	}
}

void cairo_fiber_output_from(const zend_fiber_context *ctx)
{
	cairo_fiber_data *d = cairo_fiber_data_of(ctx);
	if (apart && OG(active) == NULL && d != NULL && d->output != NULL) {
		taken(d);
	}
}

void cairo_fiber_output_idle(void)
{
	if (apart && OG(active) != NULL) {
		drop(&OG(handlers));
		OG(active) = OG(running) = NULL;
	}
}

void cairo_fiber_output_release(void)
{
	while (libc_in(orphans) != NULL) {
		OWN_LIBC_ONE(buffers, b);
		libc_take(b, orphans);
		libc_move(orphans, libc_at(b).next);
		drop(&libc_at(b).handlers);
		zend_stack_destroy(&libc_at(b).handlers);
	}
}

// The buffers of a fiber that is destroyed wait among the orphans. Out of
// line: few fibers end with one open, and every fiber that ends asks.
static zend_never_inline void orphaned(cairo_fiber_data *d)
{
	OWN_LIBC_ONE(buffers, b);
	libc_one_new(b, left_by, d);
	libc_move(libc_at(b).next, orphans);
	libc_keep(orphans, b);
}

void cairo_fiber_output_destroyed(cairo_fiber_data *d)
{
	if (UNEXPECTED(d->output != NULL)) {
		orphaned(d);
	}
}

void cairo_fiber_output_startup(void)
{
	zend_observer_fiber_switch_register(output_switch);
}

void cairo_fiber_output_request_end(void)
{
	request_forget(apart);
	request_forget(owner);
	while (libc_in(orphans) != NULL) {   // their handlers were the request's memory, which is gone
		OWN_LIBC_ONE(buffers, b);
		libc_take(b, orphans);
		libc_move(orphans, libc_at(b).next);
	}
}

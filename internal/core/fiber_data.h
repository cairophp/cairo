#ifndef CAIRO_FIBER_DATA_H
#define CAIRO_FIBER_DATA_H

#include <php.h>
#include <zend_fibers.h>

#include "fiber_calls.h"

// What Cairo keeps for each fiber, behind ONE of PHP's reserved pointers.
// PHP has six of them for the whole process (ZEND_MAX_RESERVED_RESOURCES):
// one index is a place in every fiber context, every function and every
// op_array. opcache has one, and each tracer, profiler and debugger wants
// one. Cairo had five, one for each file that keeps something for a fiber,
// and the next extension to ask got none (-1), which some then use as an
// index. So Cairo asks for one, and each of its files has a field here.

// The engine state that is a fiber's own (cairo.c).
typedef struct {
	zend_error_handling_t error_handling;
	zend_class_entry *exception_class;
	int guards;       // cairo_guard() calls running in this fiber
	int64_t told;     // when Context\DeadlineExceeded was last thrown here, on hrtime()'s clock
	int64_t stopped;  // when the code learned that its request's deadline has passed, 0: not yet
	bool unwound;     // then an unwind (exit) that cairo_guard() turns back into it
	bool exited;      // exit() ended what cairo_guard() ran here last
	cairo_fiber_calls calls;  // PHP's own functions that are calling its code (fiber_calls.h)
	zval past_memory; // the error of its request, which passed memory_limit: cairo_guard() throws it (request_memory.c)
} cairo_fiber_state;

typedef struct cairo_fiber_data {
	zend_object *context;     // fibers.c: the Cairo\Context it is bound to (a reference), or NULL
	void *local;              // fiber_local.c: its request's store, or NULL
	void *output;             // fiber_output.c: the output buffers it left open, or NULL
	zend_long request;        // fiber_local.c: the request it runs for, 0 for none
	uint64_t task;            // fibers.c: the number of the binding, which the thread gives once (cairo_running_task())
	cairo_fiber_state state;  // cairo.c
	struct cairo_fiber_data *orphan;  // fibers.c: the next whose fiber was destroyed while bound
} cairo_fiber_data;

// What Cairo keeps for the fiber whose request the running code belongs to
// (cairo_fiber_owner()), or NULL (cairo.c).
cairo_fiber_state *cairo_owner_state(void);

// The index Cairo has among PHP's reserved pointers, set at module startup.
// Hidden, so that a read is one load and not one through the linker's
// table: every fiber switch reads it several times.
extern int cairo_reserved __attribute__((visibility("hidden")));

// What Cairo keeps for the fiber, or NULL when it has kept nothing yet.
static zend_always_inline cairo_fiber_data *cairo_fiber_data_of(const zend_fiber_context *ctx)
{
	return ctx->reserved[cairo_reserved];
}

// Makes it: zeroes, which is nothing kept and PHP's normal error handling.
// NULL when there is no memory for it. A fiber's is freed when PHP destroys
// its context, or by fibers.c where the fiber was still bound to a context
// then (cairo_fiber_context_destroyed()). PHP's main context is not
// destroyed as a fiber's is, so its data is the thread's own and is never
// freed.
cairo_fiber_data *cairo_fiber_data_make(zend_fiber_context *ctx);

// Frees what was kept for a fiber that PHP has destroyed.
void cairo_fiber_data_free(cairo_fiber_data *d);

// What Cairo keeps for the fiber, made when missing.
static zend_always_inline cairo_fiber_data *cairo_fiber_data_for(zend_fiber_context *ctx)
{
	cairo_fiber_data *d = ctx->reserved[cairo_reserved];
	return EXPECTED(d != NULL) ? d : cairo_fiber_data_make(ctx);
}

// Takes the reserved pointer, at module startup, before anything of Cairo
// uses it: FAILURE when PHP has none left.
zend_result cairo_fiber_data_startup(void);

#endif

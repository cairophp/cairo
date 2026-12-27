// What Cairo keeps for each fiber. See fiber_data.h.

#include <stdlib.h>

#include <php.h>
#include <zend_extensions.h>
#include <zend_fibers.h>
#include <zend_observer.h>

#include "extension.h"
#include "fiber_data.h"
#include "fiber_local.h"
#include "fiber_output.h"
#include "fibers.h"
#include "own.h"

int cairo_reserved = -1;

// PHP's main context of the thread's PHP request. PHP makes a new one for
// each PHP request (classic mode: many on one thread), so this is wiped
// when one first asks for it.
static __thread cairo_fiber_data main_data;

cairo_fiber_data *cairo_fiber_data_make(zend_fiber_context *ctx)
{
	cairo_fiber_data *d;
	if (ctx == EG(main_fiber_context)) {
		main_data = (cairo_fiber_data){0};
		d = &main_data;
	} else {
		// Not the request's memory: made inside a fiber switch, where an
		// allocation that passes memory_limit could not raise its error.
		// PHP's pointer keeps it, or nothing when there was no memory.
		OWN_LIBC_ONE(cairo_fiber_data, made);
		libc_one(made);
		libc_give(d, made);
	}
	ctx->reserved[cairo_reserved] = d;
	return d;
}

// One observer for all of Cairo's files, so that each has let go of what
// the fiber held before the memory is freed, whatever order PHP calls its
// observers in.
static void fiber_destroyed(zend_fiber_context *ctx)
{
	cairo_fiber_data *d = ctx->reserved[cairo_reserved];
	if (d == NULL) {
		return;
	}
	cairo_local_fiber_destroyed(d);
	cairo_fiber_output_destroyed(d);
	ctx->reserved[cairo_reserved] = NULL;
	if (d != &main_data && !cairo_fiber_context_destroyed(d)) {
		cairo_fiber_data_free(d);
	}
}

static cairo_fiber_data *given(cairo_fiber_data *d)
{
	return d;
}
// unsafe: a fiber's data is made by cairo_fiber_data_make() alone, which
// gives it to PHP's reserved pointer, and fiber_destroyed() alone takes it
// out of there. Whoever calls cairo_fiber_data_free() has taken it out of
// where it was kept: fiber_destroyed() out of that pointer, and fibers.c,
// which keeps the data of a fiber that was still bound, out of its list.
MAKES_LIBC_ONE(given);

void cairo_fiber_data_free(cairo_fiber_data *d)
{
	OWN_LIBC_ONE(cairo_fiber_data, gone);
	libc_one_new(gone, given, d);
}

int cairo_reserved_pointer(void)
{
	return cairo_reserved;
}

zend_result cairo_fiber_data_startup(void)
{
	cairo_reserved = zend_get_resource_handle("cairo");
	if (cairo_reserved < 0) {
		return FAILURE;  // every reserved pointer is taken
	}
	zend_observer_fiber_destroy_register(fiber_destroyed);
	return SUCCESS;
}

// App::timeSlice(): the fiber that has had its PHP thread for a whole slice
// gives way to the thread's other fibers. Go finds the thread (timeslice.go)
// and interrupts it; this is the interrupt, in whatever fiber is running.

#include <stdatomic.h>

#include <php.h>

#include "timeslice.h"

// By thread id: ASKED by Go, taken by the thread, or left for Go to ask
// again: REFUSED where the fiber cannot give way for a while, SOON where it
// can a few opcodes on.
enum { NOT_ASKED, ASKED, REFUSED, SOON };

static atomic_int slice_over[CAIRO_MAX_THREADS];
static int64_t slice_ns;

void cairo_timeslice_of(int64_t ns)
{
	slice_ns = ns;
}

void cairo_timeslice_over(int tid)
{
	if (tid >= 0 && tid < CAIRO_MAX_THREADS) {
		atomic_store(&slice_over[tid], ASKED);
	}
}

int cairo_timeslice_left(int tid)
{
	int state = tid >= 0 && tid < CAIRO_MAX_THREADS ? atomic_load(&slice_over[tid]) : NOT_ASKED;
	return state == REFUSED ? 1 : state == SOON ? 2 : 0;
}

// Cairo\Internal\endSlice() parks the fiber unless the code that runs is
// Cairo's own: whether it did.
static bool give_way(zend_string *file)
{
	zval fn, ret, args[2];
	ZVAL_STRING(&fn, "Cairo\\Internal\\endSlice");
	if (file != NULL) {
		ZVAL_STR_COPY(&args[0], file);
	} else {
		ZVAL_NULL(&args[0]);
	}
	ZVAL_DOUBLE(&args[1], (double)slice_ns / 1e9);
	ZVAL_UNDEF(&ret);
	call_user_function(NULL, NULL, &fn, &ret, 2, args);
	bool gave = Z_TYPE(ret) == IS_TRUE;
	zval_ptr_dtor(&fn);
	zval_ptr_dtor(&args[0]);
	zval_ptr_dtor(&ret);
	return gave;
}

// What the thread says of a slice it did not end.
static void leave(int tid, int state)
{
	int asked = NOT_ASKED;   // unless Go has asked again meanwhile
	atomic_compare_exchange_strong(&slice_over[tid], &asked, state);
}

// The thread's interrupt. The fiber that had its slice may have waited or
// ended since Go looked: the one that runs in its place has had no slice
// yet and is left alone.
static void cairo_timeslice_interrupt(int tid)
{
	int asked = ASKED;
	if (!atomic_compare_exchange_strong(&slice_over[tid], &asked, NOT_ASKED) || cairo_fiber_ran() < slice_ns / 2) {
		return;
	}
	zend_string *file;
	switch (cairo_fiber_may_give_way(&file)) {
	case CAIRO_GIVES_WAY:
		if (!give_way(file)) {
			leave(tid, REFUSED);
		}
		break;
	case CAIRO_GIVES_WAY_SOON:
#if PHP_VERSION_ID >= 80400
		// PHP takes an interrupt that its handler asks for at its next
		// place for one, and not before the code has moved on.
		leave(tid, ASKED);
		zend_atomic_bool_store_ex(&EG(vm_interrupt), true);
#else
		leave(tid, SOON);   // PHP 8.3 would take it again right here
#endif
		break;
	default:
		leave(tid, REFUSED);
	}
}

const cairo_extension cairo_timeslice = {.interrupt = cairo_timeslice_interrupt};

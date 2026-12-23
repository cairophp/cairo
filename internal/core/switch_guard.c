// A fatal error inside a fiber switch: see switch_guard.h.

#include <php.h>

#include "extension.h"
#include "switch_guard.h"

static __thread bool caught;   // a switch caught a fatal error, to raise again

void cairo_switch_guarded(void (*fn)(void *), void *arg)
{
	if (EG(bailout) != NULL) {
		fn(arg);
		return;
	}
	bool failed = false;
	zend_try {
		fn(arg);
	} zend_catch {
		failed = true;
	} zend_end_try();
	if (failed) {
		caught = true;
		// This thread's own flag, which cairo_switch_fatal() answers at the next
		// safe point: also on the thread that runs server.php before any
		// request, which has no slot of the threads (cairo_vm_interrupt()).
		zend_atomic_bool_store_ex(&EG(vm_interrupt), true);
	}
}

void cairo_switch_fatal(void)
{
	if (UNEXPECTED(caught)) {
		caught = false;
		zend_bailout();
	}
}

void cairo_switch_request_end(void)
{
	caught = false;
}

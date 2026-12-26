// A fatal error inside a fiber switch: see switch_guard.h.

#include <php.h>

#include "extension.h"
#include "switch_guard.h"
#include "own.h"

static __thread bool caught;   // a switch caught a fatal error, to raise again

void cairo_switch_guarded(void (*fn)(void *), void *arg)
{
	zend_execute_data *running = EG(current_execute_data);
	bool failed = false;
	zend_try {
		fn(arg);
	} zend_catch {
		failed = true;
	} zend_end_try();
	if (failed) {
		// The bailout forgot which code runs, and PHP notes that for the
		// context it leaves once its observers are back.
		EG(current_execute_data) = running;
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

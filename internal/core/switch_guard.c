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
		cairo_vm_interrupt(cairo_thread_id());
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

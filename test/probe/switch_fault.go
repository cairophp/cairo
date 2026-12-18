package probe

// A fatal error at the next fiber switch of the calling PHP thread, for
// test/switch_fault_test.go: an allocation past memory_limit can fail there,
// but no test can choose that moment. internal/core/fiber_local.c calls
// cairo_switch_test_fault() where request-local state moves, and only a
// binary with this package defines it.

/*
#include <stdbool.h>

#define CAIRO_E_ERROR 1
extern void zend_error_noreturn(int type, const char *format, ...) __attribute__((noreturn));

static __thread bool armed;

static void cairo_switch_test_arm(void)
{
	armed = true;
}

void cairo_switch_test_fault(void)
{
	if (armed) {
		armed = false;
		zend_error_noreturn(CAIRO_E_ERROR, "a fatal error at a fiber switch, made by a test");
	}
}
*/
import "C"

import "github.com/cairophp/cairo"

func init() {
	// On the calling thread: probe.fail_switch is quick, so it runs there.
	cairo.QuickFunc("probe.fail_switch", func(struct{}) (bool, error) {
		C.cairo_switch_test_arm()
		return true, nil
	})
}

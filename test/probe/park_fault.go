package probe

// A fatal error where the next wait of the calling PHP thread begins, for
// test/fatal_shutdown_test.go: the tables that note a wait can find no
// memory there, but no test can choose that moment. internal/core/parked.c
// calls cairo_park_test_fault() as a fiber's wait begins, and only a binary
// with this package defines it.

/*
#include <stdbool.h>

#define CAIRO_E_ERROR 1
extern void zend_error_noreturn(int type, const char *format, ...) __attribute__((noreturn));

static __thread bool park_fault;

static void cairo_park_test_arm(void)
{
	park_fault = true;
}

void cairo_park_test_fault(void)
{
	if (park_fault) {
		park_fault = false;
		zend_error_noreturn(CAIRO_E_ERROR, "a fatal error where a wait begins, made by a test");
	}
}
*/
import "C"

import "github.com/cairophp/cairo"

func init() {
	// On the calling thread: probe.fail_park is quick, so it runs there.
	cairo.QuickFunc("probe.fail_park", func(struct{}) (bool, error) {
		C.cairo_park_test_arm()
		return true, nil
	})
}

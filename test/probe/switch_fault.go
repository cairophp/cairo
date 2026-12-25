package probe

// A fatal error at a fiber switch of the calling PHP thread, for
// test/switch_fault_test.go: an allocation that the memory limit refuses can
// fail there, but no test can choose that moment. internal/core/fiber_local.c
// calls cairo_switch_test_fault() where request-local state moves, and only
// a binary with this package defines it.

/*
#define CAIRO_E_ERROR 1
extern void zend_error_noreturn(int type, const char *format, ...) __attribute__((noreturn));

static __thread int armed;  // the calls until the one that fails; 0: none does

static void cairo_switch_test_arm(int after)
{
	armed = after + 1;
}

void cairo_switch_test_fault(void)
{
	if (armed > 0 && --armed == 0) {
		zend_error_noreturn(CAIRO_E_ERROR, "a fatal error at a fiber switch, made by a test");
	}
}
*/
import "C"

import (
	"errors"

	"github.com/cairophp/cairo"
)

func init() {
	// On the calling thread: probe.fail_switch is quick, so it runs there.
	// The next step of that thread fails, or the one after as many as
	// "after" says have gone well.
	cairo.QuickFunc("probe.fail_switch", func(in struct {
		After int `json:"after,omitempty"`
	}) (bool, error) {
		if in.After < 0 || in.After > 1000 {
			return false, errors.New("after is 0 to 1000")
		}
		C.cairo_switch_test_arm(C.int(in.After))
		return true, nil
	})
}

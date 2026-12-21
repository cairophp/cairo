package probe

// What Cairo's own PHP left as the last error on PHP's main context between
// the fibers of the requests, for test/last_errors_test.go: nothing moves it
// to a request, so it must leave none. internal/core/fiber_local.c calls
// cairo_main_errors_test_seen() each time the main context gives way to a
// request's fiber, and only a binary with this package defines it.

/*
#include <stdatomic.h>
#include <stdbool.h>

static atomic_long seen, left;

void cairo_main_errors_test_seen(bool was_left)
{
	atomic_fetch_add(&seen, 1);
	if (was_left) {
		atomic_fetch_add(&left, 1);
	}
}

static long cairo_main_errors_seen(void) { return atomic_load(&seen); }
static long cairo_main_errors_left(void) { return atomic_load(&left); }
*/
import "C"

import "github.com/cairophp/cairo"

// MainErrors is how many times the main context gave way to a request's
// fiber since the server started, and how many of those it left a last error.
type MainErrors struct {
	Seen int64 `json:"seen"`
	Left int64 `json:"left"`
}

func init() {
	cairo.QuickFunc("probe.main_errors", func(struct{}) (MainErrors, error) {
		return MainErrors{Seen: int64(C.cairo_main_errors_seen()), Left: int64(C.cairo_main_errors_left())}, nil
	})
}

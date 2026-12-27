package probe

// For test/handoff_test.go. A fiber that begins to wait hands its thread
// straight to the next ready fiber (handoff() in internal/core/fibers.c),
// which nothing that PHP code sees tells apart from the way through the
// loop. fibers.c calls cairo_handoff_test_seen() at each one, and only a
// binary with this package defines it.

/*
#include <stdatomic.h>

static atomic_long handoffs;

void cairo_handoff_test_seen(void)
{
	atomic_fetch_add(&handoffs, 1);
}

static long cairo_handoffs_seen(void) { return atomic_load(&handoffs); }
*/
import "C"

import "github.com/cairophp/cairo"

func init() {
	// How many hand-offs the process has made, on all its threads.
	cairo.QuickFunc("probe.handoffs", func(struct{}) (int64, error) {
		return int64(C.cairo_handoffs_seen()), nil
	})
}

package probe

// For test/last_errors_test.go. What Cairo's own PHP left as the last error
// on PHP's main context between the fibers of the requests: nothing moves
// it to a request, so it must leave none. internal/core/fiber_local.c calls
// cairo_main_errors_test_seen() each time the main context gives way to a
// request's fiber, and only a binary with this package defines it. And what
// a thread keeps of the requests in flight, and a take of a request's state
// that finds no memory.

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

// internal/core/fiber_local.c: the thread's entries of requests, and those that hold a state.
extern void cairo_local_request_entries(unsigned int *entries, unsigned int *held);

// internal/sapi/last_errors.c asks it before it takes a state: armed with
// n, the nth take from then on, on this thread, finds no memory.
static __thread int no_memory;

bool cairo_last_errors_test_no_memory(void)
{
	return no_memory > 0 && --no_memory == 0;
}

static void cairo_no_memory_arm(int n) { no_memory = n; }
*/
import "C"

import "github.com/cairophp/cairo"

// MainErrors is how many times the main context gave way to a request's
// fiber since the server started, and how many of those it left a last error.
type MainErrors struct {
	Seen int64 `json:"seen"`
	Left int64 `json:"left"`
}

// RequestEntries is what the calling PHP thread keeps for the requests
// that a fiber of it is bound to (internal/core/fiber_local.c).
type RequestEntries struct {
	Entries uint32 `json:"entries"`
	Held    uint32 `json:"held"`
}

func init() {
	// On the calling thread, as the entries are the thread's.
	cairo.QuickFunc("probe.request_entries", func(struct{}) (RequestEntries, error) {
		var e, h C.uint
		C.cairo_local_request_entries(&e, &h)
		return RequestEntries{Entries: uint32(e), Held: uint32(h)}, nil
	})
	cairo.QuickFunc("probe.no_memory_at_take", func(in struct {
		N int `json:"n"`
	}) (bool, error) {
		C.cairo_no_memory_arm(C.int(in.N))
		return true, nil
	})
	cairo.QuickFunc("probe.main_errors", func(struct{}) (MainErrors, error) {
		return MainErrors{Seen: int64(C.cairo_main_errors_seen()), Left: int64(C.cairo_main_errors_left())}, nil
	})
}

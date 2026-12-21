package probe

// A fatal error when a world's arrays grow, for test/world_fault_test.go: an
// allocation past memory_limit can fail there, but no test can choose that
// moment. internal/core/worlds.c calls cairo_worlds_test_room_fault() before
// it grows them, and only a binary with this package defines it.

/*
#include <stdbool.h>

static __thread int room_fault;

bool cairo_worlds_test_room_fault(void)
{
	return room_fault > 0 && --room_fault == 0;
}

static void cairo_worlds_room_fault_arm(int n) { room_fault = n; }
*/
import "C"

import "github.com/cairophp/cairo"

func init() {
	// On the calling thread: armed with n, the nth growth of a world from
	// then on, on that thread, fails.
	cairo.QuickFunc("probe.fail_world_room", func(in struct {
		N int `json:"n"`
	}) (bool, error) {
		C.cairo_worlds_room_fault_arm(C.int(in.N))
		return true, nil
	})
}

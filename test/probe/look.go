package probe

// For test/offload_look_test.go. A PHP thread that gave another PHP thread
// an offload() job, or a job's result, looks for what comes back before it
// sleeps, and leaves such looks out while they catch nothing (looks() in
// internal/core/loop.c), which nothing that PHP code sees tells apart from
// a thread that sleeps at once. loop.c calls cairo_look_test_seen() for
// each, and only a binary with this package defines it.

/*
static __thread long looks[3];   // left out, caught nothing, caught something

void cairo_look_test_seen(int what)
{
	if (what >= 0 && what < 3) {
		looks[what]++;
	}
}

static long cairo_looks_seen(int what) { return looks[what]; }
*/
import "C"

import "github.com/cairophp/cairo"

type looks struct {
	LeftOut int64 `json:"left_out"`
	Missed  int64 `json:"missed"`
	Caught  int64 `json:"caught"`
}

func init() {
	// The looks of the calling PHP thread for what another PHP thread
	// sends back: a quick function runs on the thread that called it.
	cairo.QuickFunc("probe.looks", func(struct{}) (looks, error) {
		return looks{
			LeftOut: int64(C.cairo_looks_seen(0)),
			Missed:  int64(C.cairo_looks_seen(1)),
			Caught:  int64(C.cairo_looks_seen(2)),
		}, nil
	})
}

package probe

// For test/fatal_answer_test.go: how much memory of libc's the process
// holds, where glibc tells. What Go copies for C is libc's, and PHP's own
// memory and Go's heap are not.

/*
#include <stdint.h>
#include <malloc.h>

// Two steps: where __GLIBC_PREREQ is no macro (musl), no #if may call it.
#ifdef __GLIBC__
#if __GLIBC_PREREQ(2, 33)
#define TELLS_HELD
#endif
#endif

static int64_t cairo_malloc_held(void)
{
#ifdef TELLS_HELD
	struct mallinfo2 held = mallinfo2();
	return (int64_t)(held.uordblks + held.hblkhd);
#else
	return -1;
#endif
}
*/
import "C"

import "github.com/cairophp/cairo"

func init() {
	// The bytes that malloc() has given out and not got back, and -1 where
	// the C library does not say.
	cairo.QuickFunc("probe.malloc_held", func(struct{}) (int64, error) {
		return int64(C.cairo_malloc_held()), nil
	})
}

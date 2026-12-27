// The allocator's freed memory, given back to the system. The static binary
// on musl allocates with mimalloc, which gives back memory that was freed
// only on the slow path of an allocation (every so many thousand of them on
// a thread) and never when a thread ends. A PHP thread that serves requests
// seldom takes that path: its requests allocate in PHP's own memory. And a
// PHP thread allocates a few MiB with malloc() as it starts (PHP's tables of
// functions and classes for the thread) and frees them as it ends, so where
// threads are replaced (maxRequests(), maxMemory(), a reload) the memory of
// each one that ended stayed: 20 MB more than musl's allocator a server
// with 2 PHP threads, 37 MB and growing with 8. The calls below are
// mimalloc's documented mi_collect(): forced at the end of a thread
// (thread_start.c), and not forced every 10 s from internal/sapi/alloctrim.go.

#include <stddef.h>

#include "alloc_trim.h"

// mimalloc's, where the binary has it: a weak reference is NULL otherwise,
// so a binary with another allocator links and trims nothing.
extern void mi_collect(bool force) __attribute__((weak));

void cairo_alloc_trim(bool force)
{
	if (mi_collect != NULL) {
		mi_collect(force);
	}
}

bool cairo_alloc_trims(void)
{
	return mi_collect != NULL;
}

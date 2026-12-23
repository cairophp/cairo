#ifndef CAIRO_ALLOC_TRIM_H
#define CAIRO_ALLOC_TRIM_H

#include <stdbool.h>

// Gives the allocator's freed memory back to the system, where the binary's
// allocator is mimalloc (the static binary on musl: scripts/build-static.sh);
// with any other allocator it does nothing. force: everything that is free,
// at once; otherwise only what has been free for mimalloc's purge delay
// (4 s), so a buffer that is freed and taken again all the time is not given
// back and faulted in again. From any thread: mimalloc collects the calling
// thread's heap and the arenas that all threads share.
void cairo_alloc_trim(bool force);

// Whether cairo_alloc_trim() does anything in this binary.
bool cairo_alloc_trims(void);

#endif

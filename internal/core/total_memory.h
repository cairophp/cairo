#ifndef CAIRO_TOTAL_MEMORY_H
#define CAIRO_TOTAL_MEMORY_H

#include <stdbool.h>
#include <stdint.h>

// How much memory the PHP threads have together, and when the requests that
// come have to wait for some of it (total_memory.c). Only for threads whose
// requests run side by side (request_memory.c), which count for it.

// From how many bytes on requests wait, 0 for never: once, before the
// threads start.
void cairo_total_memory_limit(int64_t bytes);

// This thread has `has` bytes of the system, `held` of them for requests,
// what those under way are expected to need yet included.
void cairo_total_memory_tell(int64_t has, int64_t held);

// What a request that begins now is taken for.
int64_t cairo_total_memory_expected(void);

// A request of this thread is over that had `most` bytes at a time.
void cairo_total_memory_ended(int64_t most);

// Whether a thread that has requests leaves the next one waiting.
bool cairo_total_memory_full(void);

#endif

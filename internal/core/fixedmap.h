#ifndef CAIRO_FIXEDMAP_H
#define CAIRO_FIXEDMAP_H

#include <stddef.h>

// While it is on, a mapping that the calling thread asks for the way
// opcache asks for its shared memory replaces nothing, and shared
// anonymous memory of 2 MiB or more that it asks for with no address
// begins at a multiple of 2 MiB (fixedmap.c). On around PHP's module
// startup.
void cairo_fixedmap_guard(int on);

// For the test: what becomes of a mapped page when its address is asked
// for that way. Bit 0: under the guard the call was refused and the page
// is as it was. Bit 1: under the guard a free address is given as asked.
// Bit 2: without the guard the page was replaced, as the system call
// does. -1 when a mapping failed, -2 where the binary does not define
// mmap().
int cairo_fixedmap_probe(void);

// For the test: shared anonymous memory of len bytes asked for with no
// address, under the guard or not. Bit 0: it begins at a multiple of
// 2 MiB. Bit 1: the page behind it is mapped by nobody (true by chance
// alone without the guard). -1 when the mapping failed, -2 where the
// binary does not define mmap().
int cairo_fixedmap_probe_shared(size_t len, int guard);

#endif

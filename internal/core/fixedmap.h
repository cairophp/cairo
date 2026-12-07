#ifndef CAIRO_FIXEDMAP_H
#define CAIRO_FIXEDMAP_H

// While it is on, a mapping that the calling thread asks for the way
// opcache asks for its shared memory replaces nothing (fixedmap.c). On
// around PHP's module startup.
void cairo_fixedmap_guard(int on);

// For the test: what becomes of a mapped page when its address is asked
// for that way. Bit 0: under the guard the call was refused and the page
// is as it was. Bit 1: under the guard a free address is given as asked.
// Bit 2: without the guard the page was replaced, as the system call
// does. -1 when a mapping failed, -2 where the binary does not define
// mmap().
int cairo_fixedmap_probe(void);

#endif

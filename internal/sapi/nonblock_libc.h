#ifndef CAIRO_NONBLOCK_LIBC_H
#define CAIRO_NONBLOCK_LIBC_H

// Makes the call of libc's that a fiber left to Go (nonblock_libc.c), on
// the calling thread, and writes what it did into call, or frees call when
// its fiber waits no more.
void cairo_libc_call(void *call);

#endif

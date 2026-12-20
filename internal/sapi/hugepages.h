#ifndef CAIRO_HUGEPAGES_H
#define CAIRO_HUGEPAGES_H

// One pass over the shared anonymous memory of the process (opcache's
// compiled scripts and the JIT's code, APCu's cache): each 2 MiB of it that
// is in use and not yet one huge page is made one (MADV_COLLAPSE). Returns
// how many it made, or -1 when this kernel cannot, and then no later pass
// can either. One caller at a time: it keeps its list without a lock.
int cairo_hugepages_collapse(void);

// What the constructor that moves Cairo's code (hugecode.c) took the command
// line for, before Go read it: 1 for a server with huge pages on, 0 for
// anything else, -1 where this build moves no code.
int cairo_hugecode_asked(void);

#endif

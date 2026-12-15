#ifndef CAIRO_HUGEPAGES_H
#define CAIRO_HUGEPAGES_H

// One pass over the shared anonymous memory of the process (opcache's
// compiled scripts and the JIT's code, APCu's cache): each 2 MiB of it that
// is in use and not yet one huge page is made one (MADV_COLLAPSE). Returns
// how many it made, or -1 when this kernel cannot, and then no later pass
// can either. One caller at a time: it keeps its list without a lock.
int cairo_hugepages_collapse(void);

#endif

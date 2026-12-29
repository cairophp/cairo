#ifndef CAIRO_NONBLOCK_SQLITE_H
#define CAIRO_NONBLOCK_SQLITE_H

#include <stdbool.h>

// Before PHP runs any code: has SQLite tell of a shared cache.
void nb_sqlite_startup(void);

// Whether connections of the process share a SQLite cache, or may: SQLite's
// waits hold their thread then (nonblock_sqlite.c says why).
bool nb_sqlite_shares(void);

#endif

#ifndef CAIRO_WORLD_REPEATS_H
#define CAIRO_WORLD_REPEATS_H

#include <php.h>

// What a class registers with the thread under a name (a stream wrapper, a
// stream filter, a class alias) and remembers in a static: a second world
// starts with that static as declared and registers again. On a thread with
// worlds the same registration again is a success, not PHP's refusal.

// Those names are also what a program's threads get of it (cairo run).
PHP_FUNCTION(cairo_registered);

// Wraps PHP's functions, at module startup.
void cairo_world_repeats_startup(void);

// At request shutdown, after the worlds: frees the thread's tables.
void cairo_world_repeats_shutdown(void);

#endif

#ifndef CAIRO_WORLD_REPEATS_H
#define CAIRO_WORLD_REPEATS_H

// What a class registers with the thread under a name (a stream wrapper, a
// stream filter, a class alias) and remembers in a static: a second world
// starts with that static as declared and registers again. On a thread with
// worlds the same registration again is a success, not PHP's refusal.

// Wraps PHP's functions, at module startup.
void cairo_world_repeats_startup(void);

// At request shutdown, with the worlds: frees the thread's tables.
void cairo_world_repeats_shutdown(void);

// After request shutdown: the tables were the request's memory.
void cairo_world_repeats_request_end(void);

#endif

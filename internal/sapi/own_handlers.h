#ifndef CAIRO_OWN_HANDLERS_H
#define CAIRO_OWN_HANDLERS_H

#include <stdbool.h>

#include <php.h>

// The error handlers that a request set and has not taken back yet
// (set_error_handler() around a call, restore_error_handler() after it).
// PHP has one stack of them for the thread, so where such a call waited, the
// errors of the thread's other requests went to this one's handler, and a
// restore of theirs took it away. A request's stand on the thread's own, which
// the app set before it served: a switch to another request takes them off,
// and the way back puts them there again. They move with the last errors of
// calls (last_errors.h).
//
// A handler that runs is none meanwhile, as PHP has it: one that waits (it
// writes the error to a database) left the others without the app's handler.
//
// What a request has set as it ends stays, for the thread, as an app sets it
// in a file that its first request includes.
#define CAIRO_HANDLERS_MAX 8   // of one request at a time; more of them stay where they are

typedef struct {
	int count;       // of what follows, the last one is in force; 0: nothing was taken
	bool on_base;    // they stand on the thread's own handler
	zval handler[CAIRO_HANDLERS_MAX];
	int levels[CAIRO_HANDLERS_MAX];
} cairo_own_handlers;

// The running request has none of its own. Called first as the thread comes to
// its first request, it notes what the thread's are.
bool cairo_own_handlers_empty(void);

// Moves them into h, which is all zero, and the thread's own is in force.
void cairo_own_handlers_take(cairo_own_handlers *h);
void cairo_own_handlers_give(cairo_own_handlers *h);
void cairo_own_handlers_drop(cairo_own_handlers *h);

// What is set now is the thread's from here on: a request has ended, or a
// program begins to answer requests on its own thread.
void cairo_own_handlers_stay(void);

// The PHP request of the thread ends (before, and after its memory is gone).
void cairo_own_handlers_shutdown(void);
void cairo_own_handlers_request_end(void);

#endif

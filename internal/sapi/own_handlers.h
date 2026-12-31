#ifndef CAIRO_OWN_HANDLERS_H
#define CAIRO_OWN_HANDLERS_H

#include <stdbool.h>

#include <php.h>

#include "own.h"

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
typedef struct {
	zval handler;
	int levels;      // error_reporting's, of the errors it is for
} cairo_own_handler;

typedef struct {
	LIBC_MEM(cairo_own_handler) set;   // as many as there were, the last one was in force; none: nothing was taken
	bool on_base;                      // they stand on the thread's own handler
} cairo_own_handlers;

// The running request has none of its own. Called first as the thread comes to
// its first request, it notes what the thread's are.
bool cairo_own_handlers_empty(void);

// Moves them into h, which is all zero, and the thread's own is in force.
// Where libc has no memory for them the request loses them, as it loses its
// last errors then: left where they are, they had the errors of others.
void cairo_own_handlers_take(cairo_own_handlers *h);
void cairo_own_handlers_lose(void);
void cairo_own_handlers_give(cairo_own_handlers *h);
// After a fatal error (request_memory is false) only the list itself is freed.
void cairo_own_handlers_drop(cairo_own_handlers *h, bool request_memory);

// What is set now is the thread's from here on: a request has ended, or a
// program begins to answer requests on its own thread.
void cairo_own_handlers_stay(void);

// The PHP request of the thread ends (before, and after its memory is gone).
void cairo_own_handlers_shutdown(void);
void cairo_own_handlers_request_end(void);

#endif

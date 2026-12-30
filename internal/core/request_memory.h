#ifndef CAIRO_REQUEST_MEMORY_H
#define CAIRO_REQUEST_MEMORY_H

#include <php.h>

// memory_limit is each request's own where the requests of a thread run side
// by side (request_memory.c). PHP counts the memory of a thread, so the
// thread keeps an account for each request: what its fibers allocated and
// did not free. An account is part of what the thread has for the request
// (fiber_local.c), and all zeroes is a new one.
typedef enum {
	CAIRO_MEMORY_OF_REQUEST,
	CAIRO_MEMORY_OF_PROGRAM,   // the program of a thread that serves requests as well (cairo run)
	CAIRO_MEMORY_OF_THREAD,    // the thread's own: Cairo's loop, and what outlives the requests
} cairo_memory_owner;

typedef struct {
	cairo_memory_owner owner;
	int64_t used;      // below 0 when it freed what another account allocated
	int64_t from;      // what it had as cairo_guard() ended: its code has memory_limit again from there
	int64_t peak;
	bool begun;        // counted among the thread's requests
	int64_t promised;  // what it was taken for as it began (total_memory.c)
	int64_t room;      // what it may have past memory_limit, to end in order
#ifdef ZEND_HAS_OOM
	zend_oom_info error;   // PHP's memory error, which came as its fiber was about to wait
#endif
} cairo_request_memory;

// Each request of this thread has the limit for itself from now on.
void cairo_request_memory_begin(void);

// Whether that is so. Never with a PHP before 8.3, which ends its whole PHP
// request at the limit.
bool cairo_request_memory_on(void);

// The code of m runs from now on; NULL: the thread's own. guarded: under
// cairo_guard(), which can end it alone, or a task of the app that belongs to
// no request, which the thread's own account has to have room for.
void cairo_request_memory_enter(cairo_request_memory *m, bool guarded);

// The code that runs came under cairo_guard(), or left it.
void cairo_request_memory_guarded(bool guarded);

// The request of m is over, and m goes.
void cairo_request_memory_end(cairo_request_memory *m);

// The thread's PHP request is over, or its accounts are gone.
void cairo_request_memory_forget(void);

// An event was decoded, with no limit, when the thread had `before` bytes:
// the limit is in force again, and the event is billed to the request it is
// for. False when it is more than a request may have.
bool cairo_request_memory_took_event(size_t before);

// Whether the thread leaves the next request waiting: it has some under way,
// and the server's memory is almost full (total_memory.c).
bool cairo_request_memory_full(void);

// Whether what the thread keeps for itself has passed memory_limit.
bool cairo_request_memory_thread_full(void);

zend_result cairo_request_memory_startup(void);

#endif

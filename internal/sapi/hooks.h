#ifndef CAIRO_HOOKS_H
#define CAIRO_HOOKS_H

#include <php.h>

#include <stdbool.h>
#include <stdint.h>
#include <time.h>

#include "extension.h"

// The clock of cairo_stack_deadline() and PHP's hrtime(), in nanoseconds.
static inline int64_t cairo_mono_ns(void)
{
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
}

// Waits for socket fd to be readable (or writable), for a hook of a call
// that would block: timeout seconds at most (below 0: none). Inside a fiber
// only the fiber waits (Cairo\Internal\Hooks::wait); outside one, a
// classic request's wait ends at its deadline. Returns 1 when the socket is
// ready, 0 when the runtime declined (block as usual), -1 at the timeout,
// -2 with an exception thrown (the context ended, the deadline), -3 when
// the socket was closed meanwhile, -4 with an exception thrown for a wait
// that did not begin (another fiber waits on the socket). pgsql: the wait
// is libpq's, under Hook::PGSQL instead of Hook::SOCKETS.
int cairo_hook_wait(int fd, int write, double timeout, bool pgsql);

// Whether no wait can park the running fiber. PHP lets none switch here: in
// any destructor before PHP 8.4, and in what one_at_a_time.c runs. Or its
// collector runs a destructor, from PHP 8.4 on in a fiber of the collector's
// own. What waits there waits with the thread, as on a thread's own stack,
// until the deadline of the request (cairo_stack_deadline()).
// nonblock_free.c counts the collections.
bool cairo_hook_held(void);

// Whether the running code is in a fiber, and a hook may make its wait the
// fiber's: not where it is held (cairo_hook_held()).
bool cairo_hook_fiber(void);

// cairo_fiber_parks() for a hook: not where the fiber is held either.
bool cairo_hook_parks(void);

// Whether the exception on its way says that a context ended. A wait that
// one ends had begun, and what it waited for still comes; a wait that was
// refused (a socket that another fiber waits on) throws something else.
bool cairo_hook_ended(void);

// A wait on connection fd ended with its question open (the context ended,
// the deadline): the answer still comes, and whoever uses the connection
// next would take it for an answer of their own. Shuts the connection and
// drops what has arrived, so its next use fails: what arrives after the
// shutdown resets it (TCP) or is refused (a unix socket). Keeps errno.
void cairo_hook_cut(int fd);

// Argument n (from 1) of call was read as the integer value, and PHP's own
// function reads it again: one that PHP converted (a float, a numeric
// string, a bool, null) is that integer from here on, so a notice that PHP
// gave with the conversion is given once.
void cairo_read_as(zend_execute_data *call, uint32_t n, zend_long value);

// The runtime hooks; hookops.go adds them to the SAPI module.
extern const cairo_extension cairo_function_hooks;   // function_hook.c
extern const cairo_extension cairo_socket_hooks;     // socket_hook.c

#endif

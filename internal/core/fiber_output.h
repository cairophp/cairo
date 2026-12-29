#ifndef CAIRO_FIBER_OUTPUT_H
#define CAIRO_FIBER_OUTPUT_H

#include <php.h>

#include "fiber_data.h"

// Output buffers of a fiber's own. PHP keeps one stack of output buffers
// (ob_start()) for a thread. Where the requests of a thread run side by
// side (fiber mode), a fiber that waits with a buffer open would leave it to
// whichever fiber runs next: that one's echo lands in it, and the buffer
// that either closes next is the other's, with another request's page in
// it. So on such a thread each fiber has a stack of its own, swapped in and
// out of PHP's at every fiber switch, as Swoole does for its coroutines. A
// fiber that the app made itself (new Fiber) has none: it writes into the
// buffers of the code that resumed it, as under PHP. A thread that serves
// one request at a time keeps PHP's one stack.

// cairo_fiber_buffers(): void
// From now on each fiber that the calling thread's scheduler runs has its
// own output buffers.
PHP_FUNCTION(cairo_fiber_buffers);

// cairo_output_drop(int $level): void
// Drops the output buffers above $level with what they hold, without
// calling their handlers: an offload thread's job begins with the buffers
// the thread had before its first job (OffloadWorker).
PHP_FUNCTION(cairo_output_drop);

// cairo_output_end(int $level): string
// Ends the output buffers above $level as PHP ends those of a request: one
// that its ob_start() made not removable too, which ob_end_flush() leaves
// there for ever, and each into the one below. The lowest one's text is the
// result when it is a plain buffer; with a callback it goes through that and
// on down, as the others do.
PHP_FUNCTION(cairo_output_end);

// The buffers that the running fiber has open go to the thread's own code: the
// program's file has ended, and PHP ends what it left open after its shutdown
// functions, as it does a script's.
void cairo_fiber_output_to_thread(void);

// The same of ctx, which waits and never runs again: exit() ended the program
// while its file waited. From the thread's own code.
void cairo_fiber_output_from(const zend_fiber_context *ctx);

// The running fiber has done its job and waits for the next one, which
// must not begin inside a buffer that this one left open: drops them, with
// what they hold. Called from PHP functions only.
void cairo_fiber_output_idle(void);

// Drops the buffers that fibers left open as they ended. From PHP functions
// only, never inside a fiber switch: what a handler holds may have a
// destructor, which is PHP code.
void cairo_fiber_output_release(void);

// PHP destroys the fiber that d is of, which never ran again: the buffers
// it left open (d->output) are dropped at the next
// cairo_fiber_output_release().
void cairo_fiber_output_destroyed(cairo_fiber_data *d);

// Registers the fiber switch observer, at module startup.
void cairo_fiber_output_startup(void);

// After request shutdown: the buffers were the request's memory.
void cairo_fiber_output_request_end(void);

#endif

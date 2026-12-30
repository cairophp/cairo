// How another thread interrupts a PHP thread: through the VM's own flag.
#ifndef CAIRO_INTERRUPT_FLAG_H
#define CAIRO_INTERRUPT_FLAG_H

#include <php.h>

// The calling thread, PHP thread tid, can be interrupted from now on; and no
// more, because its globals go.
void cairo_interrupt_register(int tid);
void cairo_interrupt_unregister(int tid);

// Whether cairo_interrupt() asked since the last call of this: a deadline
// has passed.
bool cairo_interrupt_asked(int tid);

#ifdef ZEND_HAS_OOM
// Where PHP was when it came to raise the memory error that it had noted.
typedef enum {
	CAIRO_RAISED_BEFORE,  // the VM, with an opcode that has not begun
	CAIRO_RAISED_INSIDE,  // C code in the middle of one, about to call PHP
	CAIRO_RAISED_UNKNOWN, // another thread's ask came in that very moment
} cairo_raised;

// Says which, and takes the error's state away: the error is the caller's
// from here on.
cairo_raised cairo_error_taken(int tid);
#endif

#endif

// A fatal error of a script on a thread that serves others beside it. See
// script_fatal.c.

#ifndef CAIRO_SCRIPT_FATAL_H
#define CAIRO_SCRIPT_FATAL_H

#include <php.h>

#include "fiber_data.h"

// How the thread was as a script began.
typedef struct {
	cairo_fiber_data *fiber;   // the script's, NULL in classic mode
	bool blocked;     // no fiber could switch
	bool collector;   // PHP's collector was off
} cairo_script_thread;

// Around the script, and around its shutdown functions.
cairo_script_thread cairo_script_begins(void);

// Whether the code that runs is a script's. For a thread that has PHP.
bool cairo_script_runs(void);

// The script has ended. Returns whether a fatal error ended it, and takes
// back what PHP then did to the whole thread.
bool cairo_script_ended(cairo_script_thread was);

// The global variables of code that a fatal error ended move from its frames
// into their table. While the frames are there.
void cairo_globals_home(void);

// A script of this PHP request was ended by a fatal error, and what its stack
// held is still there.
bool cairo_script_left_memory(void);

// The thread's loop is over: PHP is to end this request as one that a fatal
// error ended, when one ended a script of it.
void cairo_script_fatal_shutdown(void);

zend_result cairo_script_fatal_startup(void);

#endif

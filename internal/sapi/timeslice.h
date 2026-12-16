#ifndef CAIRO_TIMESLICE_H
#define CAIRO_TIMESLICE_H

#include <stdint.h>

#include "extension.h"

// The time slices of App::timeSlice(); timeslice.go adds this to the SAPI
// module and starts the watcher, which decides which fiber has had its
// slice.
extern const cairo_extension cairo_timeslice;

// Starts the watcher, with slices of ns nanoseconds: the fiber that has
// computed for one is interrupted on its PHP thread, where it gives way to
// the thread's other fibers at its next safe point, if it can. 0, or -1
// when the watcher's thread could not be made.
int cairo_timeslice_start(int64_t ns);

// Ends the watcher and waits for it.
void cairo_timeslice_stop(void);

#endif

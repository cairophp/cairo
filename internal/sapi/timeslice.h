#ifndef CAIRO_TIMESLICE_H
#define CAIRO_TIMESLICE_H

#include <stdint.h>

#include "extension.h"

// The time slices of App::timeSlice(); timeslice.go adds this to the SAPI
// module and decides which fiber has had its slice.
extern const cairo_extension cairo_timeslice;

// Once, before the first request: a slice is ns nanoseconds.
void cairo_timeslice_of(int64_t ns);

// Called from Go, which then interrupts the thread: the fiber that thread
// tid runs has had the thread for a whole slice. At its next safe point it
// gives way to the thread's other fibers, where it can.
void cairo_timeslice_over(int tid);

// What became of the last slice that thread tid was asked to end, where its
// fiber did not give way: 1 when it cannot for a while (Go asks again, less
// and less often), 2 when it can a few opcodes on (Go asks again shortly),
// 0 otherwise.
int cairo_timeslice_left(int tid);

#endif

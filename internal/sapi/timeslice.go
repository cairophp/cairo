package sapi

/*
#include "timeslice.h"
*/
import "C"

import (
	"context"
	"errors"
	"time"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/wire"
)

// The time slices of App::timeSlice(). Fibers do not interrupt one another:
// a request that computes has its PHP thread until it waits, and every
// request that shares the thread waits with it. So a watcher looks at the
// threads that run PHP and asks the fiber that has computed for a whole
// slice to give way: at its next safe point it parks until the thread's
// other fibers have had their turn (Cairo\Internal\endSlice in
// php/timeslice.php, Waits::giveWay()), and new requests go to other threads
// meanwhile, as they do for a thread that one fiber keeps without giving way
// (leastBusy in the core). The watcher is a thread in C (timeslice.c has
// why); this file starts and ends it. Measured on two threads with 32
// connections on a page that waits 2 ms beside one request after another
// that computes for 200 ms: the page's 90th percentile is 190 ms without
// slices and 4.0 with them, where Go's own server has 3.7.

// sliceOverride is `cairo serve --time-slice`: nil for what server.php
// declared.
var sliceOverride *time.Duration

// TimeSlice sets the time slice of the server that is about to start,
// whatever its declaration says; 0 turns the slices off.
func TimeSlice(d time.Duration) {
	sliceOverride = &d
}

func init() {
	registerC(&C.cairo_timeslice)
	registerPHP("timeslice.php")
	core.RegisterStart(startTimeSlices)
	core.RegisterOp("slices.program", func(_ context.Context, payload []byte) (any, error) {
		var declared timeSlices
		if err := wire.Unmarshal(payload, &declared); err != nil {
			return nil, err
		}
		C.cairo_timeslice_stop() // Config::timeSlice() names another than the program began with
		_, err := declared.watch()
		return nil, err
	})
}

// timeSlices is what the App declares.
type timeSlices struct {
	Seconds float64 `json:"seconds"`
}

func startTimeSlices(e *core.Engine) error {
	var declared timeSlices
	if err := e.Spec().Section("slices", &declared); err != nil {
		return err
	}
	// One request has the thread in isolated and classic mode, and a
	// script of `cairo php` declares nothing.
	if e.Spec().Isolated {
		return nil
	}
	watched, err := declared.watch()
	if watched {
		go func() {
			<-e.Stopping()
			C.cairo_timeslice_stop()
		}()
	}
	return err
}

// watch starts the watcher, unless it runs (a program's does before the
// program serves) or the slices are off, and reports whether it watches.
func (declared timeSlices) watch() (bool, error) {
	if declared.Seconds < 0 || declared.Seconds > 60 {
		return false, errors.New("timeSlice must be 0, or between 0.001 and 60 seconds")
	}
	slice := wire.Seconds(declared.Seconds)
	if sliceOverride != nil {
		slice = *sliceOverride
	}
	if slice <= 0 {
		return false, nil
	}
	if C.cairo_timeslice_start(C.int64_t(max(slice, minSlice))) != 0 {
		return false, errors.New("time slices: no thread for the watcher")
	}
	return true, nil
}

// minSlice is the shortest slice: the watcher's looks are no closer than
// that (SOONEST in timeslice.c).
const minSlice = time.Millisecond

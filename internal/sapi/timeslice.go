package sapi

/*
#include "timeslice.h"
*/
import "C"

import (
	"errors"
	"time"

	"github.com/cairophp/cairo/internal/core"
)

// The time slices of App::timeSlice(). Fibers do not interrupt one another:
// a request that computes has its PHP thread until it waits, and every
// request that shares the thread waits with it. So a goroutine looks at the
// threads that run PHP, as the blocking detector does, and asks the fiber
// that has had its thread for a whole slice to give way: at its next safe
// point it parks until the thread's other fibers have had their turn
// (Cairo\Internal\endSlice in php/timeslice.php, Waits::giveWay()), and new
// requests go to other threads meanwhile, as they do for a thread that one
// fiber keeps without giving way (leastBusy in the core). Measured on two
// threads with 32 connections on a page that waits 2 ms beside one request
// after another that computes for 200 ms: the page's 90th percentile is
// 190 ms without slices and 3.7 with them, where Go's own server has 3.6.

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
}

func startTimeSlices(e *core.Engine) error {
	var declared struct {
		Seconds float64 `json:"seconds"`
	}
	if err := e.Spec().Section("slices", &declared); err != nil {
		return err
	}
	if declared.Seconds < 0 || declared.Seconds > 60 {
		return errors.New("timeSlice must be 0, or between 0.001 and 60 seconds")
	}
	slice := time.Duration(declared.Seconds * float64(time.Second))
	if sliceOverride != nil {
		slice = *sliceOverride
	}
	// One request has the thread in isolated and classic mode, and a
	// script of `cairo php` declares nothing.
	if slice <= 0 || e.Spec().Isolated {
		return nil
	}
	slice = max(slice, minSlice)
	C.cairo_timeslice_of(C.int64_t(slice))
	go endSlices(e, slice)
	return nil
}

const (
	// minSlice is the shortest slice. A goroutine of a server that does
	// nothing else is woken for its timer up to a millisecond late, so a
	// shorter one would be this long anyway.
	minSlice = time.Millisecond
	// sliceRetry is how soon a fiber that could not give way where it was
	// is asked again: twice as long each time it still cannot, up to a
	// slice, and no longer where it can a few opcodes on (the thread says
	// which, cairo_timeslice_left() in timeslice.c).
	sliceRetry = time.Millisecond
	// slicesIdle is how often the threads are looked at while none runs
	// PHP, in slices: the first slice of a request that begins then is
	// that much longer.
	slicesIdle = 4
)

// endSlices asks the fibers that have had their slice, until the engine
// stops. It looks again when the next slice of a thread that runs PHP ends.
func endSlices(e busyThreads, slice time.Duration) {
	timer := time.NewTimer(slice)
	defer timer.Stop()
	retry := sliceRetry
	for {
		select {
		case <-e.Stopping():
			return
		case <-timer.C:
			// Not the timer's own time: the goroutine may run a
			// millisecond after it, and a fiber that began since would
			// look as if it had not run yet.
			now := time.Now()
			next, cannot, soon := slicesIdle*slice, false, false
			e.EachBusyThread(func(tid int, since time.Time) {
				if left := slice - now.Sub(since); left > 0 {
					next = min(next, left)
					return
				}
				// The fiber that was asked last and still runs did not
				// give way where it was.
				left := C.cairo_timeslice_left(C.int(tid))
				cannot, soon = cannot || left == 1, soon || left == 2
				C.cairo_timeslice_over(C.int(tid))
				e.InterruptThread(tid)
				next = min(next, slice)
			})
			switch {
			case soon:
				next = min(next, sliceRetry)
			case cannot:
				next, retry = min(next, retry), min(2*retry, slice)
			default:
				retry = sliceRetry
			}
			timer.Reset(max(next, minSlice))
		}
	}
}

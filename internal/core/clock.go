package core

/*
#include <time.h>

static long long cairo_clock_tick(void)
{
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (long long)ts.tv_sec * 1000000000 + ts.tv_nsec;
}
*/
import "C"

import (
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// The thread clock is the one that a PHP thread counts on: CLOCK_MONOTONIC
// in nanoseconds, which is hrtime() in PHP and the clock of Go's own timers.
// A time that Go and a PHP thread tell each other is a tick of it, and never
// a time of day: the system's clock is set (a virtual machine that was
// paused is put right by its agent, a laptop that slept, an admin), and a
// deadline that one side wrote as a time of day and the other read against
// the clock again had passed for every request in flight when the clock
// was set forward by more than their timeout.
//
// Go reads that clock with an origin of its own, which no API tells, so one
// time of Go's is taken beside its tick as the process starts.
var clockAt, clockTick = readClock()

// readClock is a time of Go's and the tick of the thread clock then. Three
// tries, and the one in which the least time passed between the two reads:
// a goroutine can be taken off its CPU between them.
func readClock() (time.Time, int64) {
	var at time.Time
	var tick, least int64
	for i := 0; i < 3; i++ {
		before := int64(C.cairo_clock_tick())
		now := time.Now()
		if took := int64(C.cairo_clock_tick()) - before; i == 0 || took < least {
			at, tick, least = now, before+took/2, took
		}
	}
	return at, tick
}

// tickOf is the tick of the thread clock at t, a time that Go's clock made
// (time.Now()).
func tickOf(t time.Time) int64 { return clockTick + int64(t.Sub(clockAt)) }

// timeOf is the time of Go's at tick, for what is compared with other times
// of Go's clock: since when a thread runs, when a wait began. Its time of
// day is the one of a system clock that nobody set since the process began.
func timeOf(tick int64) time.Time { return clockAt.Add(time.Duration(tick - clockTick)) }

// Tick is the tick of the thread clock at which the deadline t passes, and
// false for one that nobody who counts in nanoseconds can be told
// (wire.UnixNano: a gRPC client may ask for 292 years, and a Rust function
// reads its deadline as a time of day). A deadline that is past is a tick
// that is past, 1 at least: 0 is no deadline. One that Go's clock made (a
// context's) is its exact tick; one that is only a time of day is as far
// away as the system's clock has it now.
func Tick(t time.Time) (int64, bool) {
	now := time.Now()
	left := t.Sub(now)
	if _, told := wire.UnixNano(t); !told && left > 0 {
		return 0, false
	}
	return max(tickOf(now)+int64(left), 1), true
}

// atTick is the deadline that passes at tick, for a context of Go's: its
// timers count to it on the same clock, and its time of day, which code of
// an app may read, is the one that the system's clock has for it now.
func atTick(tick int64) time.Time {
	now := time.Now()
	return now.Add(time.Duration(tick - tickOf(now)))
}

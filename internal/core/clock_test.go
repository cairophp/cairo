package core

import (
	"context"
	"math"
	"testing"
	"time"
)

// Go's own clock and the thread clock count the same time: a time of Go's
// is the tick that the thread clock has then, and back.
func TestATimeOfGosIsItsTick(t *testing.T) {
	at, tick := readClock()
	if off := time.Duration(tickOf(at) - tick); off < -time.Millisecond || off > time.Millisecond {
		t.Errorf("the tick of a time read beside the thread clock is %v from that clock", off)
	}
	now := time.Now()
	if back := timeOf(tickOf(now)); back.Sub(now) != 0 {
		t.Errorf("timeOf(tickOf(%v)) = %v", now, back)
	}
}

// A context's deadline is told to a PHP thread as its tick, to the
// nanosecond, and a tick that PHP names is that deadline for a context of
// Go's: what is left is the same on both sides.
func TestADeadlineIsItsTick(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	tick, ok := Tick(deadline)
	if want := tickOf(deadline); !ok || tick != want {
		t.Errorf("Tick of a context's deadline = %d, %v, want %d", tick, ok, want)
	}
	if back := atTick(tick); back.Sub(deadline) != 0 {
		t.Errorf("atTick(%d) = %v, want %v", tick, back, deadline)
	}
	if left := time.Until(atTick(tick)); left <= 29*time.Second || left > 30*time.Second {
		t.Errorf("%v are left of 30 s", left)
	}
}

// A deadline that is only a time of day (a gRPC client's, a stored one) is
// as far away as the clock has it, one that is past is a tick that is past
// and never 0, which is none, and one that nanoseconds do not count to is
// none.
func TestADeadlineThatIsATimeOfDay(t *testing.T) {
	const year = 365 * 24 * time.Hour
	for _, c := range []struct {
		name string
		in   time.Duration
		ok   bool
	}{
		{"in 5 s", 5 * time.Second, true},
		{"a second ago", -time.Second, true},
		{"in 40 years", 40 * year, true},
		{"in 292 years, the longest a gRPC client asks for", math.MaxInt64, false},
	} {
		now := time.Now()
		tick, ok := Tick(now.Add(c.in).Round(0)) // Round(0): a time of day alone
		if ok != c.ok || !ok && tick != 0 {
			t.Errorf("%s: Tick = %d, %v", c.name, tick, ok)
		} else if off := time.Duration(tick-tickOf(now)) - c.in; ok && (tick < 1 || off < -100*time.Millisecond || off > 100*time.Millisecond) {
			t.Errorf("%s: the tick %d is %v from where the clock has it", c.name, tick, off)
		}
	}
	if tick, ok := Tick(time.Date(2600, 1, 1, 0, 0, 0, 0, time.UTC)); ok || tick != 0 {
		t.Errorf("a deadline in the year 2600: Tick = %d, %v, want none", tick, ok)
	}
	for _, past := range []time.Time{time.Unix(1, 0), {}} {
		if tick, ok := Tick(past); !ok || tick != 1 {
			t.Errorf("a deadline at %v: Tick = %d, %v, want 1", past, tick, ok)
		}
	}
}

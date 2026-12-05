package core

import (
	"sync/atomic"
	"time"
)

// The goroutine that looks out for its thread's next operation.
//
// An operation that finds every goroutine of its thread asleep costs two
// wake-ups of threads: Go's, which the PHP thread pays with a system call
// before the goroutine runs, and then the PHP thread's, which has gone to
// sleep by the time the result is there. On a cloud VM that was 45 of the
// 48 µs of a call that a fiber makes alone, and what the hand-over itself
// costs is 3. So the goroutine that finished an operation does not sleep at
// once: for watchFor it reads a slot of the thread, where submit leaves the
// next operation instead of waking anyone, and a fiber that calls again
// finds both sides awake (cairophp/benchmarks, IMPROVEMENTS.md, step 32).
//
// One goroutine of a thread watches at a time, and not always:
//
//   - not while watchBelow operations or more are under way. Their results
//     come in a stream then, which the thread takes many at a time, and
//     one goroutine that takes one operation at a time measured a tenth to a
//     quarter slower than the goroutines that are woken for them;
//   - after a watch that caught nothing, the next one is left out, then two,
//     up to watchSkips: an operation that nothing follows (one a request,
//     or PHP that works for longer than the watch between two) would pay
//     watchFor of a CPU each time for nothing.
const (
	watchFor   = 20 * time.Microsecond
	watchBelow = 4
	watchSkips = 16
)

// watch is a thread's part in it. All but full is under the thread's mutex.
type watch struct {
	by   opWorker  // the goroutine that watches, nil when none does
	op   operation // what submit left for it
	full atomic.Bool
	skip int // how many watches the last one that caught nothing left out
	left int // and how many of them are still to leave out
}

// arm makes w, which finished an operation, the goroutine that watches, and
// reports whether it did. Not while the operation left for the last one is
// still in the slot: the next would be written over it. The caller holds
// t.mu.
func (t *thread) arm(w opWorker) bool {
	a := &t.watch
	if t.ended || a.by != nil || a.full.Load() || t.flying >= watchBelow {
		return false
	}
	if a.left > 0 {
		a.left--
		return false
	}
	a.by = w
	return true
}

// hand leaves o for the goroutine that watches, and reports whether one
// does. The caller holds t.mu.
func (t *thread) hand(o operation) bool {
	a := &t.watch
	if a.by == nil {
		return false
	}
	a.by, a.op = nil, o
	a.skip, a.left = 0, 0
	a.full.Store(true)
	return true
}

// lookOut is w watching, after arm: it returns the operation that submit
// left for it, or none when its time is up. w is then with the goroutines
// that wait for one, unless idle is false: it ends.
func (t *thread) lookOut(w opWorker) (o operation, caught, idle bool) {
	a := &t.watch
	for start := time.Now(); time.Since(start) < watchFor; {
		if a.full.Load() {
			return a.take(), true, true
		}
	}
	t.mu.Lock()
	if a.by != w {
		// submit came in between: the slot is w's.
		t.mu.Unlock()
		return a.take(), true, true
	}
	a.by = nil
	a.skip = min(max(1, 2*a.skip), watchSkips)
	a.left = a.skip
	idle = t.rest(w)
	t.mu.Unlock()
	return operation{}, false, idle
}

// take empties the slot for the goroutine it was filled for.
func (a *watch) take() operation {
	o := a.op
	a.op = operation{} // nothing of a request is kept past its operation
	a.full.Store(false)
	return o
}

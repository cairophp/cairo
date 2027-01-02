package core

/*
#include "outbox.h"
*/
import "C"

import (
	"sync/atomic"
	"time"
	"unsafe"
)

// A call that looks for its own answer.
//
// A PHP thread queues its answer for Go and writes a descriptor, Go's poller
// wakes the collecting goroutine for it, and that one hands the answer to
// the goroutine of the request, which sleeps on a channel: two sleeps and
// two wake-ups in Go for each answer. On a server that has nothing else to
// do, that was a third of a short request (4 CPUs, one connection, a page
// that only prints: 10,000 requests a second and 147 µs of CPU for each,
// with 7.4 sleeps of a thread; 14,600 and 106 µs with 4.6 when the request
// looks). So the goroutine of a call that a thread took a moment ago does
// not sleep at once: for lookTime it has the collecting goroutine's place at
// its thread's outbox (cairo_outbox_look()), reads the queue's head with no
// call, and hands on whatever comes, its own answer among it (deliver).
//
// It is for a server with CPUs to spare and for an answer that comes soon,
// and costs the others next to nothing:
//
//   - only a call that is the one call in flight looks. With another one
//     in flight the goroutine that looks is in the way of its answer, which
//     it hands on and then goes on looking, on the processor that the
//     answer's goroutine was made ready on: four connections on two threads
//     had a 99th percentile of 356 µs with a look for each call that its
//     thread held alone, 308 this way and 261 with none, for as many
//     answers a second;
//   - only while two CPUs are free beside those that run PHP: the goroutine
//     that looks keeps one busy, and with 2 PHP threads on 2 CPUs the same
//     page was answered 8% less often with a look for each call (11,000
//     requests a second to 10,200), because the thread that had the call
//     waited for a CPU;
//   - after a look that caught nothing the next one is left out, then two,
//     up to lookSkips: a page whose PHP takes longer than the look would
//     pay lookTime of a CPU each time. A page of 200 µs of PHP measured the
//     same with the look as without (cairophp/benchmarks, IMPROVEMENTS.md,
//     step 82).
const (
	lookTime  = 50 * time.Microsecond
	lookSkips = 16
)

// looks is the engine's count of the looks to leave out.
type looks struct {
	skip atomic.Int32 // how many the last look that caught nothing left out
	left atomic.Int32 // and how many of them are still to leave out
}

// due reports whether a call may look now, and counts it among those left
// out when it may not.
func (l *looks) due() bool {
	for {
		n := l.left.Load()
		if n <= 0 {
			return true
		}
		if l.left.CompareAndSwap(n, n-1) {
			return false
		}
	}
}

// looked notes what a look came to. Two calls that came one right after the
// other, on threads of two outboxes, can be here at once: one of the two
// counts is then lost, and the next look sets both again.
func (l *looks) looked(caught bool) {
	if caught {
		l.skip.Store(0)
		return
	}
	n := min(max(1, 2*l.skip.Load()), lookSkips)
	l.skip.Store(n)
	l.left.Store(n)
}

// outboxQueue is where the queue of an outbox begins, in C's memory
// (outbox.c). What is there is read as a number: it is a message of C's,
// which is freed while Go may still hold what it read, and Go's collector is
// to take no such value for a pointer.
func outboxQueue(box C.int) *uintptr {
	return (*uintptr)(unsafe.Pointer(C.cairo_outbox_queue(box)))
}

// lookFor has the goroutine of call c, which a thread has just been given,
// look for the answer before it sleeps. The caller then waits as it would
// have: an answer that the look caught is in c.resp.
func (e *Engine) lookFor(c *call) {
	if c.waited {
		return // it waited for its thread, which another goroutine then names
	}
	t := c.thread
	if t == nil || t.inflight.Load() != 1 || !e.looks.due() || !e.idle(t) {
		return
	}
	o := e.outboxes.of(t)
	if C.cairo_outbox_look(o.box) == 0 {
		return // the collecting goroutine is at work, or another call looks
	}
	e.looks.looked(e.catch(c, o))
	C.cairo_outbox_looked(o.box)
}

// catch is the look, by the goroutine that has the collecting one's place at
// outbox o: it reports whether the answer of c came within lookTime.
func (e *Engine) catch(c *call, o *outbox) bool {
	for start := time.Now(); time.Since(start) < lookTime; {
		if len(c.resp) > 0 {
			return true
		}
		if atomic.LoadUintptr(o.queue) != 0 {
			e.deliver(o)
		}
	}
	return len(c.resp) > 0
}

// idle reports whether the server has nothing to do but the call that
// thread mine holds, and the CPUs for a look: no other request thread holds
// a call, and beside mine and the threads that run PHP all the same (an
// offload job, a task that outlived its request) two of the CPUs that the
// process may use are free, one for the goroutine that looks and one for
// the rest of Go, which reads the next request meanwhile.
func (e *Engine) idle(mine *thread) bool {
	busy := 1
	for i := range e.workers {
		t := e.workers[i].Load()
		if t == nil || t == mine {
			continue
		}
		if t.inflight.Load() != 0 {
			return false
		}
		if t.box.since.Load() != 0 {
			busy++
		}
	}
	for i := range e.offload {
		if t := e.offload[i].Load(); t != nil && t.box.since.Load() != 0 {
			busy++
		}
	}
	return busy+2 <= autoThreads
}

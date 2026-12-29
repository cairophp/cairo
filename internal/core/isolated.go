package core

/*
#include "isolated.h"
#include "loop.h"
*/
import "C"

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// In isolated mode a request thread runs one request at a time, so requests
// wait for a free thread, all in one queue, and a thread gets the next one
// only once it has answered. Queuing each request on a thread at once (as
// fiber mode does) leaves it behind that thread's slow requests while other
// threads sit idle: Laravel's p99 at 256 connections was 1.8-3.5 s, and is
// 0.6 s this way.
//
// The queue and the free threads are in C (isolated.c), where the thread
// that answers takes the next request in the same call: through Go, the
// answer went to the collector, which freed the slot for a goroutine that
// waited for one and then woke the thread, and the thread had gone to sleep
// meanwhile. That trip was 13% of a real request's CPU time. Free slots are
// taken first in, first out, and so are requests until the oldest has
// waited for too long (queuePolicy). The queue in C holds the ids of the
// requests: each event stays with its call in Go, which a request whose
// client leaves, or which has waited its longest, takes along, and is
// copied for the thread that takes it.
//
// A slot is a place in the pool, not a thread: recycling and reloads give it
// to the replacement (swap), and a request taken for a slot goes to the
// thread that has it then (acquireSlot).

// waitingCalls is the calls whose ids wait in C's queue, by a number that
// C keeps with the id: C's memory holds no pointer of Go's. Whether a call
// still waits is C's to say (its queue, under its lock): the thread that
// takes an id out of the queue, or the caller that removes it, is the one
// that reads the call here.
var waitingCalls struct {
	sync.Mutex
	calls []*call
	free  []int32
}

func keepWaiting(c *call) int32 {
	w := &waitingCalls
	w.Lock()
	defer w.Unlock()
	if n := len(w.free); n > 0 {
		ref := w.free[n-1]
		w.free = w.free[:n-1]
		w.calls[ref] = c
		return ref
	}
	w.calls = append(w.calls, c)
	return int32(len(w.calls) - 1)
}

// doneWaiting returns the call kept under ref and gives the number back.
func doneWaiting(ref int32) *call {
	w := &waitingCalls
	w.Lock()
	defer w.Unlock()
	c := w.calls[ref]
	w.calls[ref] = nil
	w.free = append(w.free, ref)
	return c
}

// callsWaiting is how many calls wait in C's queue for a thread.
func callsWaiting() int64 {
	w := &waitingCalls
	w.Lock()
	defer w.Unlock()
	return int64(len(w.calls) - len(w.free))
}

// startIsolated readies C's queue for n request threads, of which running
// run a request at a time (0: all of them); 0 threads in fiber mode.
func startIsolated(n, running int) error {
	if C.cairo_isolated_start(C.int(n)) != 0 {
		return errNoMemory
	}
	C.cairo_isolated_limit(C.int(running))
	return nil
}

// setIsolatedPolicy tells C's queue from when on the newest request goes
// first, and the oldest's share then. Before the PHP threads start.
func setIsolatedPolicy(p queuePolicy) {
	C.cairo_isolated_policy(C.int64_t(p.newestAfter), oldestEvery, leftMost)
}

// placeIsolated tells C which slot thread t answers for, before it starts.
func placeIsolated(t *thread) {
	slot := -1
	if t.pool == poolWorker {
		slot = t.slot
	}
	C.cairo_isolated_place(C.int(t.id), C.int(slot))
}

// queueIsolated gives call c, whose event is data with tail behind it, to a
// free request thread, or else queues it until one is free. c.thread is set
// once a thread has it (c.placed).
func (e *Engine) queueIsolated(c *call, data, tail []byte) error {
	c.data, c.tail = data, tail
	c.placed.Store(false)
	c.waited = false
	ref := keepWaiting(c)
	c.ref = ref
	s := C.cairo_isolated_dispatch(C.int64_t(c.id), C.int32_t(ref))
	if s == -1 {
		c.waited = true
		return nil // a thread that answers takes it (goIsolatedTake)
	}
	doneWaiting(ref)
	c.data, c.tail = nil, nil
	if s < -1 {
		return errNoMemory
	}
	t := acquireSlot(e.workers, int(s))
	c.thread = t
	t.inflight.Add(1)
	if err := t.begin(c, data, tail); err != nil {
		t.inflight.Add(-1)
		C.cairo_isolated_release(s)
		return err
	}
	c.placed.Store(true)
	return nil
}

// unqueue takes call c, whose context ended, out of the queue. It reports
// false when a thread has it: c.thread is set then.
func unqueue(c *call) bool {
	if !c.waited {
		return false // it never waited: a thread had it at once
	}
	if C.cairo_isolated_remove(C.int64_t(c.id)) == 1 {
		c.waited = false
		doneWaiting(c.ref) // no thread will: the id is out of the queue
		c.data, c.tail = nil, nil
		return true
	}
	for !c.placed.Load() {
		runtime.Gosched() // a thread is taking it just now
	}
	return false
}

// endedHolding is the end of request id for the slot of a thread that has
// ended, which cannot say so itself any more: the slot takes the next
// request, unless it is another request's by now.
func endedHolding(slot int, id int64) {
	C.cairo_isolated_ended(C.int(slot), C.int64_t(id))
}

// held returns the request that thread t, which has ended, can still hold
// its pool slot for: the last one it was given, whether it answered it or
// not, because a request is over only once its PHP said so, after the
// answer. Not one that still waits in its inbox (failCalls left it in the
// table): the thread that starts in its place serves that one. 0: none.
func (t *thread) held() int64 {
	t.mu.Lock()
	id := t.last.Load()
	_, queued := t.calls[id]
	t.mu.Unlock()
	if id == 0 || queued {
		return 0
	}
	return id
}

// goIsolatedTake gives call id, which waited in C's queue under ref, to the
// thread in slot, and reports whether it did: 0 when its event found no
// memory (its caller gets ErrThreadStopped). C took the id out of its queue
// first, so the call is this thread's alone: a caller whose context ended
// finds it gone there. The event is copied for the thread only now: what
// waits in the queue is Go's, and a request that leaves takes it along.
//
//export goIsolatedTake
func goIsolatedTake(slot C.int, id C.int64_t, ref C.int32_t) C.int {
	c := doneWaiting(int32(ref))
	data, tail := c.data, c.tail
	c.data, c.tail = nil, nil
	t := acquireSlot(engine.workers, int(slot))
	c.thread = t
	t.inflight.Add(1)
	// Placed before the thread has it: once it does, it can answer, and
	// the call can be another request's (requests are pooled) before this
	// goroutine runs again, so nothing here touches c after begin.
	c.placed.Store(true)
	if err := t.begin(c, data, tail); err != nil {
		t.inflight.Add(-1)
		c.resp <- nil
		return 0
	}
	return 1
}

// acquireSlot returns the thread in slot i, waiting while a recycled one is
// replaced, with sendMu held for reading.
func acquireSlot(ts []atomic.Pointer[thread], i int) *thread {
	for {
		t := ts[i].Load()
		t.sendMu.RLock()
		if !t.retired {
			return t
		}
		t.sendMu.RUnlock()
		runtime.Gosched()
	}
}

package core

import (
	"context"
	"sync"
	"time"

	"github.com/cairophp/cairo/internal/spec"
)

// ErrOverloaded is returned for a request that waited longer than the
// app's limit (App::maxQueueWait()) for a PHP thread or for a place among
// the requests in flight: it was not run, and its server says so at once,
// instead of running it for a client that has most likely given up.
var ErrOverloaded error = overloaded{}

type overloaded struct{}

func (overloaded) Error() string { return "cairo: the request waited too long for a PHP thread" }

// Overloaded is how a server tells this error from a thread that died: the
// servers do not import the core.
func (overloaded) Overloaded() bool { return true }

// queuePolicy is what the requests do that wait for a PHP thread (isolated
// mode, in C: isolated.c) or for a place in flight (gate): the newest goes
// first once the oldest has waited past newestAfter (0: always the oldest),
// and a request is refused past maxWait (0: never).
type queuePolicy struct {
	newestAfter time.Duration
	maxWait     time.Duration
}

func policyOf(s *spec.Spec) queuePolicy {
	return queuePolicy{
		newestAfter: time.Duration(s.NewestFirstAfter * float64(time.Second)),
		maxWait:     time.Duration(s.MaxQueueWait * float64(time.Second)),
	}
}

// gate is the places of the requests in flight (App::maxInFlight()), with
// the requests that wait for one in a list. A channel would hand its places
// out oldest first, always: under overload the oldest waiter is the one
// closest to its client's own timeout, and a server that serves them in
// order answers nobody in time.
type gate struct {
	mu         sync.Mutex
	free       int
	head, tail *waiter // the waiters, oldest first
	policy     queuePolicy
}

// waiter is a caller in the list. It goes back to a pool with its channel:
// made for each wait, the two were 190 bytes of garbage for every request
// of a server whose places are all taken. A wait costs what it cost on the
// channel with its select: 1.8 µs against 1.4 to 3.2, 64 callers for 16
// places.
type waiter struct {
	prev, next *waiter
	at         time.Time
	place      chan struct{} // of one: it has a value once the waiter has a place
	given      bool          // the place was given (under the gate's mu)
}

var waiters = sync.Pool{New: func() any { return &waiter{place: make(chan struct{}, 1)} }}

func newGate(n int, p queuePolicy) *gate { return &gate{free: n, policy: p} }

// acquire waits for a place. It returns ctx's error when ctx ends first, and
// ErrOverloaded after the policy's longest wait.
func (g *gate) acquire(ctx context.Context) error {
	g.mu.Lock()
	if g.free > 0 {
		g.free--
		g.mu.Unlock()
		return nil
	}
	w := waiters.Get().(*waiter)
	w.at, w.given = time.Now(), false
	w.prev, w.next = g.tail, nil
	if g.tail != nil {
		g.tail.next = w
	} else {
		g.head = w
	}
	g.tail = w
	g.mu.Unlock()
	defer waiters.Put(w)
	var limit <-chan time.Time
	if g.policy.maxWait > 0 {
		t := time.NewTimer(g.policy.maxWait)
		defer t.Stop()
		limit = t.C
	}
	var err error
	select {
	case <-w.place:
		return nil
	case <-ctx.Done():
		err = ctx.Err()
	case <-limit:
		err = ErrOverloaded
	}
	g.mu.Lock()
	given := w.given
	if !given {
		g.unlink(w)
	}
	g.mu.Unlock()
	if given { // just now: the place goes on to the next
		<-w.place
		g.release()
	}
	return err
}

// release gives the caller's place to a waiter, or frees it.
func (g *gate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	w := g.head
	if w == nil {
		g.free++
		return
	}
	if after := g.policy.newestAfter; after > 0 && time.Since(w.at) > after {
		w = g.tail
	}
	g.unlink(w)
	w.given = true
	w.place <- struct{}{} // never waits: a waiter is given one place
}

// unlink takes w out of the list. With mu held.
func (g *gate) unlink(w *waiter) {
	if w.prev != nil {
		w.prev.next = w.next
	} else {
		g.head = w.next
	}
	if w.next != nil {
		w.next.prev = w.prev
	} else {
		g.tail = w.prev
	}
	w.prev, w.next = nil, nil
}

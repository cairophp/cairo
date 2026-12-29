package core

import (
	"context"
	"sync"
	"time"

	"github.com/cairophp/cairo/internal/spec"
	"github.com/cairophp/cairo/internal/wire"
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
// but for the oldest's share of the turns, and a request is refused past
// maxWait (0: never).
type queuePolicy struct {
	newestAfter time.Duration
	maxWait     time.Duration
}

// The oldest's share. While the newest goes first, every oldestEvery-th turn
// is the oldest's: clients that wait for their answer however long it takes
// (a load test's, a service's, a proxy's) send nothing new meanwhile, so
// without a turn of their own the ones at the old end waited until their
// request's timeout. Where clients do give up, such a turn is wasted on the
// one that is about to, so each waiter that leaves the queue without a turn
// takes one from the oldest, leftMost at most, which is how the share comes
// back soon after the last of them left. Simulated with room for 290 requests
// a second: 64 clients that wait, the slowest answer after 0.8 s with every
// 4th turn and 1.4 s with every 8th; 450 requests a second whose clients
// leave after 5 s, 298 good answers a second without a share, 236 with one
// that nothing takes from, and 294 to 298 with leftMost at 4, 8 and 16.
const (
	oldestEvery = 4
	leftMost    = 8
)

func policyOf(s *spec.Spec) queuePolicy {
	return queuePolicy{
		newestAfter: wire.Seconds(s.NewestFirstAfter),
		maxWait:     wire.Seconds(s.MaxQueueWait),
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
	turns      int // since the oldest's last one, while the newest goes first
	left       int // the waiters that left and have not taken a turn from the oldest yet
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
		g.left = min(g.left+1, leftMost)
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
	if g.head == nil {
		g.free++
		return
	}
	w := g.next()
	g.unlink(w)
	w.given = true
	w.place <- struct{}{} // never waits: a waiter is given one place
}

// next returns the waiter whose turn it is, of a list that has one. With mu
// held. The same rule as newest_goes() in isolated.c.
func (g *gate) next() *waiter {
	if after := g.policy.newestAfter; after <= 0 || time.Since(g.head.at) <= after {
		return g.head
	}
	if g.turns++; g.turns < oldestEvery {
		return g.tail
	}
	g.turns = 0
	if g.left > 0 {
		g.left--
		return g.tail
	}
	return g.head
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

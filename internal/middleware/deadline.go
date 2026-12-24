package middleware

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// deadline is the context of a request under Middleware::timeout(). A
// request that PHP answers in time needs its deadline as a time and nothing
// more, and context.WithTimeout made it a timer, a place among its parent's
// children and eight allocations (0.8 to 1.6 µs of every request). So this
// context only says when it ends, and becomes the standard library's own
// (context.WithDeadline) the first time something asks whether it has
// ended: Done(), Err() from the deadline on, a context derived from it.
// Whoever waits for its end and can watch a time itself asks Pending first.
type deadline struct {
	context.Context // the request's, which ends this one too
	at              time.Time
	real            atomic.Pointer[watched]
	mu              sync.Mutex  // makes real, once
	over            atomic.Bool // the handler has returned
}

// watched is the standard library's context for a deadline.
type watched struct {
	context.Context
	cancel context.CancelFunc
}

type pendingKey struct{}

func (d *deadline) Deadline() (time.Time, bool) { return d.at, true }

func (d *deadline) Done() <-chan struct{} { return d.watch().Done() }

func (d *deadline) Err() error {
	if w := d.real.Load(); w != nil {
		return w.Err()
	}
	if d.over.Load() || !time.Now().Before(d.at) {
		return d.watch().Err()
	}
	return d.Context.Err()
}

// Value is the request's, and the standard library's once that is made: it
// finds its own context behind another by a value (a derived context's
// place among the children, context.Cause).
func (d *deadline) Value(key any) any {
	if _, ok := key.(pendingKey); ok {
		return d
	}
	if w := d.real.Load(); w != nil {
		return w.Value(key)
	}
	return d.Context.Value(key)
}

// watch returns the standard library's context for d, which it makes the
// first time: ended already when the handler has returned.
func (d *deadline) watch() *watched {
	if w := d.real.Load(); w != nil {
		return w
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if w := d.real.Load(); w != nil {
		return w
	}
	ctx, cancel := context.WithDeadline(d.Context, d.at)
	if d.over.Load() {
		cancel()
	}
	w := &watched{ctx, cancel}
	d.real.Store(w)
	return w
}

// end is the handler's return, which ends the context as the cancel of
// context.WithTimeout did.
func (d *deadline) end() {
	d.mu.Lock()
	d.over.Store(true)
	w := d.real.Load()
	d.mu.Unlock()
	if w != nil {
		w.cancel()
	}
}

// Pending returns the deadline that ctx has from the timeout middleware
// while nothing watches it: ctx ends when parent does and at that time, and
// no timer runs for it. The engine's wait for PHP's answer watches the two
// itself, with a timer it keeps. Not ok once something asked ctx whether it
// has ended, which a context that the standard library derives from it does
// as it is made: ctx.Done() is then the way to wait. Between ctx and the
// middleware's context there may be values (context.WithValue) and nothing
// that ends by itself.
func Pending(ctx context.Context) (parent context.Context, at time.Time, ok bool) {
	d, _ := ctx.Value(pendingKey{}).(*deadline)
	if d == nil || d.real.Load() != nil || d.over.Load() {
		return nil, time.Time{}, false
	}
	return d.Context, d.at, true
}

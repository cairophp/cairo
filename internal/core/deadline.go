package core

import (
	"context"
	"time"
)

// unwatched is a context whose deadline nothing watches yet: while Pending
// says so, it ends when parent does and at that time, and no timer runs for
// it. A server hands one in for a request whose timeout made none (the HTTP
// server's event, for its timeout middleware), because a request that PHP
// answers in time needs the deadline as a time alone: the context of
// context.WithTimeout and its end in await's select measured 0.8 to 1.6 µs
// of every request.
type unwatched interface {
	Pending() (parent context.Context, at time.Time, ok bool)
}

// watch returns what tells await that ctx has ended: its Done(), or, while
// its deadline is pending, the Done() of its parent and the request's own
// timer, set to the deadline. Either of those two says that ctx is about to
// end and no more: await then waits on ctx's own Done(), which is the one
// that knows.
func (r *request) watch(ctx context.Context) (done <-chan struct{}, late <-chan time.Time) {
	u, ok := ctx.(unwatched)
	if !ok {
		return ctx.Done(), nil
	}
	parent, at, ok := u.Pending()
	if !ok {
		return ctx.Done(), nil
	}
	if r.timer == nil {
		r.timer = time.NewTimer(time.Until(at))
	} else {
		r.timer.Reset(time.Until(at))
	}
	r.timed = true
	return parent.Done(), r.timer.C
}

// unwatch stops the timer of watch, before r is anybody else's.
func (r *request) unwatch() {
	if r.timed {
		r.timer.Stop()
		r.timed = false
	}
}

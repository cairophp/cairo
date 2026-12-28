package core

import "context"

// A PHP thread's life, as a context: what an operation runs under when no
// request's end is its own (work after an answer, code under
// withoutCancel()). It ends when the thread has ended. A thread that a
// fatal error ends takes the fibers that wait on it along, and an operation
// of one of them that went on had nobody to tell: a receive on a named
// channel took the next message, which was then gone, and the one after a
// restart waited beside it.

// beginLife readies the life of a thread that is about to start.
func (t *thread) beginLife() {
	t.mu.Lock()
	t.life, t.endLife = context.WithCancel(context.Background())
	t.mu.Unlock()
}

// outliving is the context of an operation under withoutCancel() while its
// request runs: it does not end with the request, but with the thread, and
// carries what the request's context carries (Go's middleware's values, and
// what a caller in Go said of itself, which rustWait reads).
type outliving struct {
	context.Context // the thread's life
	request         context.Context
}

// Value asks the life first: the standard library finds the context that
// cancels this one by a key of its own, and the request's must not be it.
func (c outliving) Value(key any) any {
	if v := c.Context.Value(key); v != nil {
		return v
	}
	return c.request.Value(key)
}

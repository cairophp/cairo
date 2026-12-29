package core

/*
#include "cairo.h"
*/
import "C"

import (
	"context"
	"time"
)

// What becomes of a call whose context ended before PHP answered it: its
// client left, or its deadline passed. Dispatch has returned by then.

// abandon sees a request through whose context ended before PHP answered:
// Dispatch has returned, and PHP still runs. The operations of its fibers
// end with ctx by themselves; the fibers that wait on the thread itself (a
// sleep, a channel) have no goroutine that sees it end, so PHP ends them.
// Past the deadline it also interrupts the thread until PHP answers: PHP
// code that never waits is stopped where it runs. A context that was
// cancelled first (its client left) still has its deadline, and the code
// is stopped there all the same. The caller counted the call among those
// of its thread that are gone, for as long as this takes; release gives back
// what the request has until PHP is done with it.
func (e *Engine) abandon(ctx context.Context, r *request, release func()) {
	c := &r.call
	t := c.thread
	e.post(t, eventOther, map[string]any{"type": "cancel", "id": c.id, "error": CtxError(ctx)})
	var late <-chan time.Time
	if at, ok := ctx.Deadline(); ok {
		timer := time.NewTimer(time.Until(at))
		defer timer.Stop()
		late = timer.C
	}
	var tick <-chan time.Time
	for {
		select {
		case a := <-c.resp:
			t.box.gone.Add(-1)
			if a != nil {
				a.free() // nobody waits for the answer any more
			}
			release()
			r.free()
			return
		case <-late:
			late = nil
			C.cairo_interrupt(C.int(t.id))
			ticker := time.NewTicker(interruptEvery)
			defer ticker.Stop()
			tick = ticker.C
		case <-tick:
			C.cairo_interrupt(C.int(t.id))
		}
	}
}

// interruptEvery is how often a request past its deadline interrupts its
// PHP thread until PHP answers.
const interruptEvery = 50 * time.Millisecond

// goCallGone tells the loop of thread tid, which is about to begin call id,
// whether the call's context has ended: its event waited in the thread's
// inbox behind the requests the thread ran, and nobody waits for its answer
// any more. The loop then answers it with nothing and PHP never learns of
// it, where the request would begin and end at its first wait. The loop asks
// only while the thread has a call that is gone (the mailbox's count).
//
//export goCallGone
func goCallGone(tid C.int, id C.longlong) C.int {
	t := engine.own(tid)
	if t == nil {
		return 0
	}
	t.mu.Lock()
	c := t.calls[int64(id)]
	gone := c != nil && c.ctx.Err() != nil
	t.mu.Unlock()
	if gone {
		return 1
	}
	return 0
}

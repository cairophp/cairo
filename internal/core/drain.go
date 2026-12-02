package core

// A request thread that was replaced at a limit of the app's
// (App::maxRequests(), App::maxMemory()) lives until the requests it holds
// have ended, and a client can keep one open for as long as it likes (a
// WebSocket, a stream that it does not read). Each such thread has the
// app's memory once more. So at most as many of them drain at a time as the
// pool has threads: a thread that reaches its limit beyond that serves on,
// and is replaced when one of them has left. No request is cut for it. A
// reload is the operator's, and is not counted.

// mayDrain takes one of those places for old, which reached a limit, or
// notes that it waits for one.
func (e *Engine) mayDrain(old *thread, reason string) bool {
	e.drainMu.Lock()
	defer e.drainMu.Unlock()
	if e.draining < len(e.workers) {
		e.draining++
		old.drains = true
		return true
	}
	old.overdue = reason
	e.log.Warn("php thread not recycled yet: the threads replaced before it still hold requests",
		"thread", old.id, "reason", reason, "draining", e.draining)
	return false
}

// drained gives the place that t had, if it had one, to a thread that waits
// for one: t has ended, or serves on because its replacement did not start.
func (e *Engine) drained(t *thread) {
	e.drainMu.Lock()
	t.overdue = "" // a thread that starts anew under t has reached no limit
	if !t.drains {
		e.drainMu.Unlock()
		return
	}
	t.drains = false
	e.draining--
	var next *thread
	var reason string
	for i := range e.workers {
		if w := e.workers[i].Load(); w != nil && w.overdue != "" {
			next, reason, w.overdue = w, w.overdue, ""
			break
		}
	}
	e.drainMu.Unlock()
	if next != nil {
		go e.retire(next, reason)
	}
}

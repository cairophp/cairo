package core

/*
#include "lend.h"
#include "outbox.h"
#include "startgate.h"
*/
import "C"

import (
	"errors"
	"os"
	"sync"
	"unsafe"
)

// outbox is Go's side of one of the queues in which the PHP threads have
// their messages for Go (outbox.h).
type outbox struct {
	box   C.int
	wake  *os.File // what its collect waits on; closed once the PHP threads have ended
	queue *uintptr // where the queue begins, in C's memory
	// One goroutine at a time hands on what was queued here: the collecting
	// one, or a call's that looks for its own answer (look.go).
	delivering sync.Mutex
	_          [64]byte // no outbox's lock shares a cache line with another's
}

type outboxes [C.CAIRO_OUTBOXES]outbox

func (all *outboxes) of(t *thread) *outbox {
	return &all[C.cairo_outbox_of(C.int(t.id))]
}

// openOutboxes opens the outboxes and starts the goroutine of each.
func (e *Engine) openOutboxes() error {
	for i := range e.outboxes {
		o := &e.outboxes[i]
		o.box = C.int(i)
		fd := C.cairo_outbox_open(o.box)
		if fd < 0 {
			return errors.New("cairo: could not open the queue from the PHP threads to Go")
		}
		o.wake, o.queue = os.NewFile(uintptr(fd), "cairo outbox"), outboxQueue(o.box)
		go e.collect(o)
	}
	return nil
}

// close ends the goroutines: no thread is left to send.
func (all *outboxes) close() {
	for i := range all {
		all[i].wake.Close() // nil, which Close takes, where the start failed before
	}
}

// collect takes what the PHP threads of outbox o have for Go, the answers to
// their calls, that they have booted and their own end, for as long as
// o.wake is open. A thread hands these over without running Go code: it
// keeps none of Go's processors, and Go's scheduler wakes nothing on the
// thread's account.
func (e *Engine) collect(o *outbox) {
	var count [8]byte
	for {
		if e.deliver(o) || C.cairo_outbox_wait(o.box) == 0 {
			continue
		}
		// Waits as a goroutine, in Go's poller: a thread that queues a
		// message meanwhile writes the descriptor.
		if _, err := o.wake.Read(count[:]); err != nil {
			return
		}
	}
}

// deliver takes what is queued in outbox o and hands each message on, and
// reports whether there was any. The collecting goroutine calls it, and the
// goroutine of a call that looks for its own answer (look.go): one of them
// at a time, from the take to the last message, because a thread's end is
// to come after its answers. Threads of two outboxes can end at the same
// time: what this changes of the engine's has a lock of its own. What it
// does for a message waits for nothing.
func (e *Engine) deliver(o *outbox) bool {
	o.delivering.Lock()
	defer o.delivering.Unlock()
	list := C.cairo_outbox_take(o.box)
	if list == nil {
		return false
	}
	// A message whose body is lent to its call leaves the list: the
	// call frees it, perhaps before this loop reads the next one.
	for m, link := list, &list; m != nil; {
		next := m.next
		t := e.table[int(m.tid)].Load()
		lent := false
		switch m.kind {
		case C.CAIRO_MSG_ANSWER, C.CAIRO_MSG_LENT:
			lent = t.answer(m)
		case C.CAIRO_MSG_READY:
			t.came.Store(true)
			t.booted()
		case C.CAIRO_MSG_EXIT:
			t.refused.Store(m.id == C.CAIRO_START_REFUSED)
			t.booted() // retire does not wait for a thread that ended before its loop
			e.threadExited(t, int(m.id))
			e.threadsWG.Done()
		}
		if lent {
			*link = next
		} else {
			link = &m.next
		}
		m = next
	}
	C.cairo_msg_free(list)
	return true
}

// answer hands PHP's answer to a call that thread t took to the goroutine
// that waits for it. It reports whether m is no longer the caller's: the call
// has it, which a large body is lent with instead of being copied here, by
// the one goroutine that collects for the threads of an outbox, or PHP has it back.
func (t *thread) answer(m *C.cairo_msg) (lent bool) {
	id := int64(m.id)
	t.mu.Lock()
	c, ok := t.calls[id]
	// Out of the table before the answer: Dispatch then reuses the call.
	delete(t.calls, id)
	t.mu.Unlock()
	phps := m.kind == C.CAIRO_MSG_LENT
	if !ok {
		if phps {
			C.cairo_lend_back(m)
		}
		return phps
	}
	t.inflight.Add(-1)
	data := unsafe.Add(unsafe.Pointer(m), C.sizeof_cairo_msg)
	if phps {
		l := (*C.cairo_lent)(data)
		data = unsafe.Add(data, C.sizeof_cairo_lent)
		c.reply.body = unsafe.Slice((*byte)(unsafe.Pointer(l.at)), int(m.blen))
		c.reply.mem, c.reply.phps, lent = unsafe.Pointer(m), true, true
	} else if body := unsafe.Add(data, m.len); m.blen >= lendMin {
		c.reply.body = unsafe.Slice((*byte)(body), int(m.blen))
		c.reply.mem, lent = unsafe.Pointer(m), true
	} else if m.blen > 0 {
		// One copy for both, each with no room behind it but its own.
		all := C.GoBytes(data, C.int(m.len+m.blen))
		c.reply.meta, c.reply.body = all[:m.len:m.len], all[m.len:]
	}
	if c.reply.meta == nil {
		c.reply.meta = C.GoBytes(data, C.int(m.len))
	}
	// Read before the send: once the reply is taken, c belongs to the next
	// request. Released after it, so that the goroutine of the request that
	// waits for this thread is the one that runs next.
	release := c.release
	c.resp <- &c.reply
	if release != nil {
		release()
	}
	return lent
}

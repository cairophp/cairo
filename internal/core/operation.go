package core

import "C"

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"runtime/debug"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// op is an operation a fiber asked Go to perform while it is suspended:
// what its name stands for (named in goops.go), and the payload it is given.
type op struct {
	ID int64
	*handler
	Payload []byte
}

// operation is an op with what it runs under and where its result goes. A
// fiber has no goroutine and no context in Go: an operation has a goroutine
// for as long as it takes (opworker.go), and runs under its request's context. These are
// copies of what the request's call holds, because the call is reused once
// PHP has answered, and an operation of a fiber that the request left
// running can end later.
type operation struct {
	op
	ctx     context.Context
	thread  *thread
	request int64
	probe   Probe // the request's, when requests are probed
	scoped  bool  // ctx was made for this operation and is in the thread's table (submit)
}

// runOp performs one operation, then wakes its fiber on the PHP thread with
// the result. The event is written into buf, the memory of the event
// before it on this goroutine, and what it returns is the memory for the
// next: an event that was a map, encoded afterwards, cost two allocations
// and 0.3 to 0.6 µs of a call (cairophp/benchmarks, IMPROVEMENTS.md, step 33).
func (e *Engine) runOp(o operation, buf []byte) []byte {
	var began time.Time
	if o.probe != nil {
		began = o.probe.WaitBegin()
	}
	res, failed := e.perform(o)
	if o.probe != nil {
		o.probe.WaitEnd(o.name, began)
	}
	if o.scoped {
		o.thread.endScope(o.ID)
	}
	buf = ioEvent(buf[:0], o.ID, res, failed)
	if err := o.thread.send(eventOther, o.request, buf); err != nil {
		e.log.Error("result not sent to its php thread", "thread", o.thread.id, "op", o.name, "err", err)
	}
	if cap(buf) > maxEventKept {
		return nil
	}
	clear(buf) // the thread has its copy: nothing of a request is kept past its operation
	return buf
}

// maxEventKept is the most memory of an event that a goroutine keeps for
// its next one: a large result is not held for as long as the goroutine
// lives.
const maxEventKept = 4 << 10

// ioEvent appends the event that tells a fiber of the end of operation id:
// its result, or what failed. It is what wire.Encode makes of the map with
// these keys, which are in the order it would write them in.
func ioEvent(b []byte, id int64, res any, failed string) []byte {
	b = wire.AppendMap(b, 3)
	if failed != "" {
		b = wire.AppendString(wire.AppendKey(b, "error"), failed)
	}
	b = wire.AppendInt(wire.AppendKey(b, "io"), id)
	if failed == "" {
		b = wire.AppendValue(wire.AppendKey(b, "result"), res)
	}
	return wire.AppendString(wire.AppendKey(b, "type"), "io")
}

// perform runs o's handler and returns its result, or what failed.
func (e *Engine) perform(o operation) (res any, failed string) {
	defer func() {
		if r := recover(); r != nil {
			res, failed = nil, panicked(e.log, o.name, r)
		}
	}()
	if o.fiber != nil {
		return o.fiber(o.ctx, o.Payload)
	}
	if o.plain == nil {
		return nil, "unknown operation " + o.name
	}
	res, err := o.plain(o.ctx, o.Payload)
	switch {
	case err == nil && o.keeps:
		return res, ""
	case o.ctx.Err() != nil:
		return nil, CtxError(o.ctx)
	case err != nil && pastDeadline(o.ctx):
		return nil, "deadline_exceeded"
	case err != nil:
		return nil, err.Error()
	}
	return res, ""
}

// pastDeadline is whether ctx's deadline has passed by the clock. A
// deadline has more than one timer: ctx's own, and those of whoever was
// given the same time (a connection's, the PHP code a handler runs). One of
// those can fail an operation before ctx itself says that it ended, and
// that failure is the deadline's all the same.
func pastDeadline(ctx context.Context) bool {
	at, has := ctx.Deadline()
	return has && !time.Now().Before(at)
}

// Panicked is what PHP is told of a call into Go named op that panicked
// with r, for an extension that takes calls of PHP's on a way of its own:
// what an operation's panic gets here.
func Panicked(op string, r any) string { return panicked(Logger(), op, r) }

// panicked is what PHP is told of an operation whose handler panicked with
// r. A panic on a goroutine of Go's ends the process, with the requests of
// every thread: one operation fails instead, and the log has the panic and
// its stack.
func panicked(log *slog.Logger, op string, r any) string {
	log.Error("operation panicked", "op", op, "panic", r, "stack", string(debug.Stack()))
	return "internal error in " + op
}

// CtxError is how an operation tells PHP that its context ended, which PHP
// turns into the context's exception: "deadline_exceeded" or "canceled".
func CtxError(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "deadline_exceeded"
	}
	return "canceled"
}

// submit starts an operation of a fiber of the calling PHP thread and
// returns the operation's id; the fiber suspends right after, and the
// goroutine that runs the operation wakes it with the result. request is the request the
// fiber belongs to, whose context the operation runs under. scope is what
// PHP derived from that context for the code that asks (Context::goScope()):
// 0 for nothing, the tick of the thread's clock at which its deadline
// passes (clock.go), or +Inf for no deadline of its own; an operation with a scope gets a context that PHP can end (goOpCancel).
// Returns -1 for a request that this thread does not hold: the caller is in
// none. A request that PHP has answered comes with its sign turned
// (-request): its fiber runs on (Context::defer(), work after
// fastcgi_finish_request()), and its operations have no context of Go's
// left, which ended with the answer, only the scope PHP gave them. Code
// under withoutCancel() comes so too while its request runs: its
// operations have the values of the request's context, and not its end.
func (e *Engine) submit(tid C.int, request int64, scope float64, o op) C.longlong {
	t := e.own(tid)
	if t == nil {
		return -1
	}
	run := operation{op: o, ctx: context.Background(), thread: t, request: -request}
	run.ID = e.nextID.Add(1)
	t.mu.Lock()
	if request >= 0 {
		c := t.calls[request]
		if c == nil {
			t.mu.Unlock()
			return -1
		}
		run.ctx, run.request, run.probe = c.ctx, request, c.probe
	} else if c := t.calls[-request]; c != nil {
		// Under withoutCancel() while its request runs: not ended with the
		// request, but with what the request's context carries (Go's
		// middleware's values, and what a caller in Go said of itself,
		// which rustWait reads).
		run.ctx = context.WithoutCancel(c.ctx)
	}
	if scope != 0 {
		var cancel context.CancelFunc
		if math.IsInf(scope, 1) {
			run.ctx, cancel = context.WithCancel(run.ctx)
		} else {
			run.ctx, cancel = context.WithDeadline(run.ctx, atTick(int64(scope)))
		}
		run.scoped = true
		t.scoped[run.ID] = cancel
	}
	t.flying++
	var w opWorker
	handed := t.hand(run)
	if !handed {
		w = t.worker()
	}
	t.mu.Unlock()
	t.box.handed = 1
	if !handed {
		e.start(w, run)
	}
	return C.longlong(run.ID)
}

// endScope frees the context that submit made for operation id.
func (t *thread) endScope(id int64) {
	t.mu.Lock()
	cancel := t.scoped[id]
	delete(t.scoped, id)
	t.mu.Unlock()
	cancel()
}

// cancelOp ends the context that submit made for operation id. An
// operation that is over is not found.
func (t *thread) cancelOp(id int64) {
	t.mu.Lock()
	cancel := t.scoped[id]
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// goOpCancel is PHP canceling a context that operation id runs under
// (Context::cancel()); the calling thread submitted it with a scope.
//
//export goOpCancel
func goOpCancel(tid C.int, id C.longlong) {
	if t := engine.own(tid); t != nil {
		t.cancelOp(int64(id))
	}
}

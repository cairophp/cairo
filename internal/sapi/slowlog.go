package sapi

import (
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// App::slowRequests(): every wait of a request's fibers already runs in Go
// (runOp), and the engine reports each one to the request's probe. That is
// a reqTiming, which adds up how long each kind of wait took, and a request
// over the threshold is logged with that breakdown.

type waitKind uint8

const (
	waitHTTP waitKind = iota
	waitSocket
	waitConnect
	waitSleep
	waitChannel
	waitOffload
	waitGRPC
	waitOther
	numWaitKinds
)

var waitKindNames = [numWaitKinds]string{"http", "socket", "connect", "sleep", "wait", "offload", "grpc", "other"}

// opKind sorts a fiber operation (see runOp) into the kind it is logged as.
func opKind(op string) waitKind {
	switch op {
	case "waitset": // a hooked curl transfer
		return waitHTTP
	case "wait":
		return waitSocket
	case "dial", "lookup", "starttls", "stoptls", "net.dial", "net.lookup":
		return waitConnect
	case "sleep":
		return waitSleep
	case "park":
		return waitChannel
	case "offload":
		return waitOffload
	}
	switch {
	case strings.HasPrefix(op, "grpc."):
		return waitGRPC
	case strings.HasPrefix(op, "net."): // Cairo\Net
		return waitSocket
	case strings.HasPrefix(op, "sync."): // a channel or a lock that the threads share by a name
		return waitChannel
	}
	return waitOther
}

// reqTiming is one request's waits, added by all its fibers at once. It is
// the request's probe in the engine.
type reqTiming struct {
	timing *timing // what reads it when the request is done
	start  time.Time
	count  [numWaitKinds]atomic.Int64
	nanos  [numWaitKinds]atomic.Int64

	// Time with at least one of the request's fibers waiting in Go. The
	// rest is PHP: running, or queued behind other fibers on the thread.
	mu      sync.Mutex
	waiting int
	since   time.Time
	covered time.Duration

	// The longest stretch its thread ran PHP without coming back to Go,
	// starting with one of this request's fibers: while it ran, every other
	// request on the thread waited.
	longest atomic.Int64
}

// Ran records one stretch of PHP that resumed this request.
func (t *reqTiming) Ran(d time.Duration) {
	for {
		old := t.longest.Load()
		if int64(d) <= old || t.longest.CompareAndSwap(old, int64(d)) {
			return
		}
	}
}

// WaitBegin marks the start of a wait and returns its start time.
func (t *reqTiming) WaitBegin() time.Time {
	now := time.Now()
	t.mu.Lock()
	if t.waiting == 0 {
		t.since = now
	}
	t.waiting++
	t.mu.Unlock()
	return now
}

// WaitEnd records one wait for the operation op that began at start.
func (t *reqTiming) WaitEnd(op string, start time.Time) {
	k := opKind(op)
	now := time.Now()
	t.count[k].Add(1)
	t.nanos[k].Add(int64(now.Sub(start)))
	t.mu.Lock()
	if t.waiting--; t.waiting == 0 {
		t.covered += now.Sub(t.since)
	}
	t.mu.Unlock()
}

// phpTime is the request's time so far with none of its fibers waiting.
func (t *reqTiming) phpTime(now time.Time) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	covered := t.covered
	if t.waiting > 0 {
		covered += now.Sub(t.since)
	}
	return now.Sub(t.start) - covered
}

// routeNamer is an event that knows its route ("GET /users/{id}").
type routeNamer interface {
	RouteName() string
}

// logSlow logs the request if it took longer than the threshold. end is
// set when the request ended without PHP's answer: deadline_exceeded, or
// canceled when the client went away.
func (tm *timing) logSlow(ev wire.Event, t *reqTiming, end string) {
	now := time.Now()
	total := now.Sub(t.start)
	if tm.slowAfter == 0 || total < tm.slowAfter {
		return
	}
	attrs := make([]any, 0, 2*(numWaitKinds+4))
	if n, ok := ev.(routeNamer); ok {
		attrs = append(attrs, "route", n.RouteName())
	}
	attrs = append(attrs, "ms", total.Milliseconds(), "php_ms", t.phpTime(now).Milliseconds(),
		"longest_run_ms", time.Duration(t.longest.Load()).Milliseconds())
	for k := range numWaitKinds {
		if n := t.count[k].Load(); n > 0 {
			ms := time.Duration(t.nanos[k].Load()).Milliseconds()
			attrs = append(attrs, waitKindNames[k], strconv.FormatInt(n, 10)+" in "+strconv.FormatInt(ms, 10)+"ms")
		}
	}
	if end != "" {
		attrs = append(attrs, "ended", end)
	}
	tm.log.Warn("slow request", attrs...)
}

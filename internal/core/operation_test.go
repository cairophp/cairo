package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// An operation that no request's end is the end of (after an answer, under
// withoutCancel()) ends with its thread, and keeps what the request's
// context carries.
func TestADetachedOperationEndsWithItsThread(t *testing.T) {
	type key struct{}
	started, ended := make(chan context.Context), make(chan error)
	RegisterOp("test.detached", func(ctx context.Context, _ []byte) (any, error) {
		started <- ctx
		<-ctx.Done()
		ended <- ctx.Err()
		return nil, ctx.Err()
	})
	t.Cleanup(func() { delete(ops, "test.detached") })
	e := &Engine{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	a := e.newThread(0, poolWorker, 0)
	t.Cleanup(func() { e.failCalls(a, true); a.endWorkers() })
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "of the request"))
	a.calls[7] = &call{id: 7, thread: a, ctx: ctx, resp: make(chan *reply, 1)}
	for _, tc := range []struct {
		name    string
		request int64
		scope   float64
		value   any
	}{
		{"after the answer", -8, 0, nil},
		{"under withoutCancel()", -7, 0, "of the request"},
		{"under withoutCancel(), with a scope", -7, math.Inf(1), "of the request"},
	} {
		if id := e.submit(0, tc.request, tc.scope, op{handler: ops["test.detached"]}); id <= 0 {
			t.Fatalf("%s: the operation was refused", tc.name)
		}
		if got := (<-started).Value(key{}); got != tc.value {
			t.Errorf("%s: it has the value %v of the request's context, want %v", tc.name, got, tc.value)
		}
	}
	cancel() // the request's end is not theirs
	select {
	case <-ended:
		t.Fatal("an operation ended with a request that it is to outlive")
	case <-time.After(20 * time.Millisecond):
	}
	queued := a.queued()
	a.endLife()
	for range 3 {
		select {
		case err := <-ended:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("an operation of a thread that ended got %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("an operation went on after its thread had ended")
		}
	}
	// The next test counts what is queued for the same thread id, so the
	// three results are there before this one ends.
	for end := time.Now().Add(5 * time.Second); a.queued() < queued+3; runtime.Gosched() {
		if time.Now().After(end) {
			t.Fatal("the results of the operations were not queued")
		}
	}
	a.beginLife() // the thread starts anew under its id
	if a.life.Err() != nil {
		t.Error("the life of a thread that starts anew is over")
	}
}

// An operation runs under the context of its request, which only the thread
// that holds the request can name. A scope gives it a context of its own,
// which ends at the scope's deadline or when PHP cancels the operation, and
// which the thread forgets when the operation is over.
func TestSubmitUnderTheRequestAndItsScope(t *testing.T) {
	started, release := make(chan context.Context), make(chan struct{})
	RegisterOp("test.ctx", func(ctx context.Context, _ []byte) (any, error) {
		started <- ctx
		<-release
		return nil, nil
	})
	t.Cleanup(func() { delete(ops, "test.ctx") })
	e := &Engine{}
	a := e.newThread(0, poolWorker, 0)
	e.newThread(1, poolWorker, 1)
	t.Cleanup(func() { e.failCalls(a, true); a.endWorkers() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.calls[7] = &call{id: 7, thread: a, ctx: ctx, resp: make(chan *reply, 1)}

	if e.submit(1, 7, 0, op{handler: ops["test.ctx"]}) != -1 || e.submit(-1, 7, 0, op{handler: ops["test.ctx"]}) != -1 ||
		e.submit(maxThreads, 7, 0, op{handler: ops["test.ctx"]}) != -1 {
		t.Error("a caller that is not thread 0 started an operation of its request")
	}
	if e.submit(0, 8, 0, op{handler: ops["test.ctx"]}) != -1 {
		t.Error("an operation started for a request the thread does not hold")
	}

	if id := int64(e.submit(0, -8, 0, op{handler: ops["test.ctx"]})); id <= 0 {
		t.Error("an operation was refused after its request's answer")
	} else {
		queued := a.queued()
		if got := <-started; got != a.life {
			t.Errorf("an operation after its request's answer runs under %v", got)
		}
		release <- struct{}{}
		for end := time.Now().Add(5 * time.Second); a.queued() == queued && time.Now().Before(end); {
			runtime.Gosched()
		}
	}

	soon := float64(tickOf(time.Now().Add(20 * time.Millisecond))) // the tick of the thread clock (clock.go)
	for _, tc := range []struct {
		name  string
		scope float64
		end   func(id int64)
		want  error
	}{
		{"a deadline", soon, func(int64) {}, context.DeadlineExceeded},
		{"canceled by PHP", math.Inf(1), a.cancelOp, context.Canceled},
		{"the request's own context", 0, func(int64) { cancel() }, context.Canceled},
	} {
		queued := a.queued()
		id := int64(e.submit(0, 7, tc.scope, op{handler: ops["test.ctx"]}))
		if id <= 0 {
			t.Fatalf("%s: the operation was refused", tc.name)
		}
		got := <-started
		a.mu.Lock()
		_, scoped := a.scoped[id]
		a.mu.Unlock()
		if scoped != (tc.scope != 0) || (got == ctx) != (tc.scope == 0) {
			t.Errorf("%s: a context of its own in the table: %v; the request's context: %v", tc.name, scoped, got == ctx)
		}
		tc.end(id)
		select {
		case <-got.Done():
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the operation's context did not end", tc.name)
		}
		if got.Err() != tc.want {
			t.Errorf("%s: the context ended with %v, want %v", tc.name, got.Err(), tc.want)
		}
		release <- struct{}{}
		// The result is an event for the thread, and the context is gone by then.
		for end := time.Now().Add(5 * time.Second); a.queued() == queued; runtime.Gosched() {
			if time.Now().After(end) {
				t.Fatalf("%s: no result was queued for the thread", tc.name)
			}
		}
		a.mu.Lock()
		left := len(a.scoped)
		a.mu.Unlock()
		if left != 0 {
			t.Errorf("%s: %d contexts left in the thread's table", tc.name, left)
		}
	}
}

// An operation is something a goroutine takes over, so the thread looks at
// its inbox before it sleeps.
func TestSubmitMakesTheThreadLook(t *testing.T) {
	e := &Engine{}
	a := e.newThread(0, poolWorker, 0)
	t.Cleanup(func() { e.failCalls(a, true); a.endWorkers() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()         // the operation ends at once
	a.box.handed = 0 // the mailbox is the thread id's, and outlives a test
	a.calls[7] = &call{id: 7, thread: a, ctx: ctx, resp: make(chan *reply, 1)}

	if e.submit(0, 7, 0, op{handler: &handler{name: "no such operation"}}); a.box.handed != 1 {
		t.Error("an operation did not mark the thread as having handed Go something")
	}
	// An offload() job that the thread gave another PHP thread before it is
	// C's to note, and stays noted.
	a.box.handed = 2
	if e.submit(0, 7, 0, op{handler: &handler{name: "no such operation"}}); a.box.handed != 3 {
		t.Errorf("an operation after an offload() job left %d of what the thread handed over, want 3", a.box.handed)
	}
	a.box.handed = 0
	for end := time.Now().Add(5 * time.Second); a.queued() < 2; runtime.Gosched() {
		if time.Now().After(end) {
			t.Fatal("the results were not queued for the thread")
		}
	}
}

// A handler that panics fails its own operation: on a goroutine of Go's the
// panic would end the process, with the requests of every thread.
func TestAnOperationThatPanicsFailsAlone(t *testing.T) {
	RegisterOp("test.panic", func(context.Context, []byte) (any, error) {
		var m map[string]int
		m["x"] = 1
		return nil, nil
	})
	RegisterFiberOp("test.fiberpanic", func(context.Context, []byte) (any, string) {
		panic("out of range")
	})
	t.Cleanup(func() { delete(ops, "test.panic"); delete(ops, "test.fiberpanic") })
	var logged strings.Builder
	e := &Engine{log: slog.New(slog.NewTextHandler(&logged, nil))}
	for _, name := range []string{"test.panic", "test.fiberpanic"} {
		res, failed := e.perform(operation{op: op{handler: ops[name]}, ctx: context.Background()})
		if res != nil || failed != "internal error in "+name {
			t.Errorf("%s: its fiber is told %v, %q", name, res, failed)
		}
		if !strings.Contains(logged.String(), "op="+name) || !strings.Contains(logged.String(), "operation_test.go") {
			t.Errorf("%s: the log has no panic with its stack: %s", name, logged.String())
		}
	}
}

// overdue is a context past its deadline whose own timer has not said so
// yet.
type overdue struct{ context.Context }

func (overdue) Deadline() (time.Time, bool) { return time.Now().Add(-time.Millisecond), true }

// An operation that fails past its context's deadline is told as the
// deadline's, also when another timer of the same deadline failed it before
// the context's own: PHP then throws the context's exception either way.
func TestAnOperationFailedPastItsDeadlineIsTheDeadlines(t *testing.T) {
	RegisterOp("test.late", func(context.Context, []byte) (any, error) { return nil, errors.New("i/o timeout") })
	t.Cleanup(func() { delete(ops, "test.late") })
	e := &Engine{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	late := operation{op: op{handler: ops["test.late"]}, ctx: overdue{context.Background()}}
	if _, failed := e.perform(late); failed != "deadline_exceeded" {
		t.Errorf("past its deadline the fiber is told %q", failed)
	}
	inTime, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	if _, failed := e.perform(operation{op: op{handler: ops["test.late"]}, ctx: inTime}); failed != "i/o timeout" {
		t.Errorf("before its deadline the fiber is told %q", failed)
	}
}

// An operation that takes something hands it to its fiber although its
// context ended meanwhile: nobody else has it. One that took nothing, and
// any other operation, is told as the end of the context.
func TestWhatAnOperationTookReachesItsFiber(t *testing.T) {
	took := func(context.Context, []byte) (any, error) { return "a message", nil }
	RegisterOp("test.other", took)
	RegisterTakingOp("test.takes", took)
	RegisterTakingOp("test.takesnothing", func(ctx context.Context, _ []byte) (any, error) { return nil, ctx.Err() })
	names := []string{"test.other", "test.takes", "test.takesnothing"}
	t.Cleanup(func() {
		for _, name := range names {
			delete(ops, name)
		}
	})
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	e := &Engine{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	var got []string
	for _, name := range names {
		res, failed := e.perform(operation{op: op{handler: ops[name]}, ctx: ended})
		got = append(got, fmt.Sprint(res, failed))
	}
	if want := []string{"<nil>canceled", "a message", "<nil>canceled"}; !slices.Equal(got, want) {
		t.Errorf("the fibers are told %q, want %q", got, want)
	}
}

// The event of a finished operation is written key by key, and PHP reads
// it as the map it was: the bytes are the map's encoding, also behind what
// the memory held before.
func TestTheEventOfAnOperationIsItsMapEncoded(t *testing.T) {
	for _, tc := range []struct {
		name   string
		res    any
		failed string
		want   map[string]any
	}{
		{"a result", map[string]any{"rows": 3, "ok": true}, "", map[string]any{"type": "io", "io": int64(9), "result": map[string]any{"rows": 3, "ok": true}}},
		{"no result", nil, "", map[string]any{"type": "io", "io": int64(9), "result": nil}},
		{"bytes", []byte("body"), "", map[string]any{"type": "io", "io": int64(9), "result": []byte("body")}},
		{"an error", nil, "canceled", map[string]any{"type": "io", "io": int64(9), "error": "canceled"}},
		{"an error beside a result", "left over", "refused", map[string]any{"type": "io", "io": int64(9), "error": "refused"}},
	} {
		kept := append(make([]byte, 0, 64), "the event before"...)
		if got, want := ioEvent(kept[:0], 9, tc.res, tc.failed), wire.Encode(tc.want); !bytes.Equal(got, want) {
			t.Errorf("%s: the event is %q, want %q", tc.name, got, want)
		}
	}
}

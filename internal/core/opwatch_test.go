package core

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// One goroutine of a thread watches at a time, the operation left for it is
// its own until it has taken it, and nobody watches a thread that has four
// operations under way or has ended.
func TestOneGoroutineWatchesAndTakesWhatIsLeftForIt(t *testing.T) {
	e := &Engine{}
	a := e.newThread(0, poolWorker, 0)
	first, second := make(opWorker, 1), make(opWorker, 1)

	a.mu.Lock()
	if !a.arm(first) || a.arm(second) {
		t.Error("want the first goroutine to watch, and no second one beside it")
	}
	if !a.hand(operation{op: op{ID: 41}}) || a.hand(operation{op: op{ID: 42}}) {
		t.Error("want one operation left for the goroutine that watches, and the next one not")
	}
	// The operation is still in the slot: whoever watched now would have
	// the next one written over it.
	if a.arm(second) {
		t.Error("a goroutine watches while the last operation is not taken")
	}
	a.mu.Unlock()
	if o, caught, _ := a.lookOut(first); !caught || o.ID != 41 {
		t.Errorf("the goroutine that watched took operation %d (caught: %v), want 41", o.ID, caught)
	}

	a.mu.Lock()
	a.flying = watchBelow
	if a.arm(second) {
		t.Errorf("a goroutine watches with %d operations under way", watchBelow)
	}
	a.flying = watchBelow - 1
	if !a.arm(second) {
		t.Errorf("no goroutine watches with %d operations under way", watchBelow-1)
	}
	a.mu.Unlock()

	// An operation that comes as the time is up is not lost: the goroutine
	// asks once more under the thread's mutex.
	a.mu.Lock()
	a.hand(operation{op: op{ID: 43}})
	a.watch.full.Store(false) // as lookOut's loop saw it just before
	a.mu.Unlock()
	if o, caught, _ := a.lookOut(second); !caught || o.ID != 43 {
		t.Errorf("the operation that came as the time was up: took %d (caught: %v), want 43", o.ID, caught)
	}

	a.mu.Lock()
	a.ended = true
	if a.arm(first) {
		t.Error("a goroutine watches for a thread that has ended")
	}
	a.mu.Unlock()
}

// A watch that caught nothing leaves the next one out, then two, four, up
// to watchSkips; one that caught an operation starts that anew.
func TestAWatchThatCaughtNothingBacksOff(t *testing.T) {
	e := &Engine{}
	a := e.newThread(0, poolWorker, 0)
	w := make(opWorker, 1)
	miss := func() {
		t.Helper()
		a.mu.Lock()
		armed := a.arm(w)
		a.mu.Unlock()
		if !armed {
			t.Fatal("no goroutine watches, want one")
		}
		if _, caught, idle := a.lookOut(w); caught || !idle {
			t.Fatalf("a watch with no operation: caught %v, waits for the next %v", caught, idle)
		}
		a.mu.Lock()
		a.idle = a.idle[:0]
		a.mu.Unlock()
	}
	leftOut := func() int {
		a.mu.Lock()
		defer a.mu.Unlock()
		for n := 0; ; n++ {
			if a.arm(w) {
				a.watch.by = nil
				return n
			}
		}
	}

	for _, want := range []int{1, 2, 4, 8, 16, watchSkips, watchSkips} {
		miss()
		if got := leftOut(); got != want {
			t.Fatalf("after a watch that caught nothing %d were left out, want %d", got, want)
		}
	}
	miss()
	a.mu.Lock()
	a.arm(w) // one of those to leave out
	a.watch.by = w
	a.hand(operation{})
	a.mu.Unlock()
	a.lookOut(w)
	if got := leftOut(); got != 0 {
		t.Errorf("after a watch that caught an operation %d were left out, want none", got)
	}
}

// Every operation runs once and reports once, however the goroutines of a
// thread take the watch in turn: a few at a time, so that one watches while
// others finish, with pauses of every length around the watch's own.
func TestNoOperationIsLostBetweenWatches(t *testing.T) {
	var ran atomic.Int64
	RegisterOp("test.count", func(context.Context, []byte) (any, error) {
		ran.Add(1)
		return nil, nil
	})
	t.Cleanup(func() { delete(ops, "test.count") })
	e := &Engine{}
	a := e.newThread(0, poolWorker, 0)
	t.Cleanup(func() { e.failCalls(a, true); a.endWorkers() })
	a.calls[7] = &call{id: 7, thread: a, ctx: context.Background(), resp: make(chan *reply, 1)}

	const total = 20000
	queued := a.queued()
	for i := 0; i < total; {
		for burst := min(1+i%3, total-i); burst > 0; burst-- {
			if e.submit(0, 7, 0, op{handler: ops["test.count"]}) <= 0 {
				t.Fatal("an operation was refused")
			}
			i++
		}
		// From no pause to twice the watch, so that operations come while
		// a goroutine watches, as its time is up, and after.
		for start, pause := time.Now(), time.Duration(i%9)*watchFor/4; time.Since(start) < pause; {
		}
	}
	for end := time.Now().Add(20 * time.Second); a.queued()-queued < total; runtime.Gosched() {
		if time.Now().After(end) {
			t.Fatalf("%d of %d operations ran and %d reported", ran.Load(), total, a.queued()-queued)
		}
	}
	if got := ran.Load(); got != total {
		t.Errorf("%d operations ran, want %d", got, total)
	}
	// A goroutine reports its operation before it counts it as done.
	flying := func() int {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.flying
	}
	for end := time.Now().Add(5 * time.Second); flying() != 0; runtime.Gosched() {
		if time.Now().After(end) {
			t.Fatalf("%d operations are still counted as under way after all have reported", flying())
		}
	}
}

package core

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// lateContext is a context as a server hands one in for a request with a
// timeout: it has a deadline, and makes the standard library's context for
// it only when it is asked whether it has ended.
type lateContext struct {
	parent context.Context
	at     time.Time
	once   sync.Once
	real   context.Context
	stop   context.CancelFunc
	asked  atomic.Bool
}

func (l *lateContext) watched() context.Context {
	l.once.Do(func() {
		l.real, l.stop = context.WithDeadline(l.parent, l.at)
		l.asked.Store(true)
	})
	return l.real
}

func (l *lateContext) Deadline() (time.Time, bool) { return l.at, true }
func (l *lateContext) Done() <-chan struct{}       { return l.watched().Done() }
func (l *lateContext) Err() error                  { return l.watched().Err() }
func (l *lateContext) Value(key any) any           { return l.parent.Value(key) }

func (l *lateContext) Pending() (context.Context, time.Time, bool) {
	return l.parent, l.at, !l.asked.Load()
}

func late(t *testing.T, in time.Duration) (*lateContext, context.CancelFunc) {
	t.Helper()
	parent, cancel := context.WithCancel(context.Background())
	l := &lateContext{parent: parent, at: time.Now().Add(in)}
	t.Cleanup(func() {
		l.watched()
		l.stop()
		cancel()
	})
	return l, cancel
}

// A context is watched by its Done(), and one whose deadline is pending by
// its parent and the request's timer, which free stops: the next request
// that has the timer finds nothing of this one in it.
func TestWatch(t *testing.T) {
	r := requests.Get().(*request)
	std, cancel := context.WithCancel(context.Background())
	defer cancel()
	if done, late := r.watch(std); done != std.Done() || late != nil || r.timed {
		t.Fatal("a context with no pending deadline is not watched by its Done() alone")
	}

	l, _ := late(t, 20*time.Millisecond)
	done, tick := r.watch(l)
	if done != l.parent.Done() || tick == nil || !r.timed {
		t.Fatal("a pending deadline is not watched by its parent and a timer")
	}
	if l.asked.Load() {
		t.Fatal("the context was asked")
	}
	select {
	case <-tick:
		if time.Now().Before(l.at) {
			t.Fatal("the timer ended before the deadline")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the timer never ended")
	}

	// The same timer for the next deadline, and none of it after free.
	far, _ := late(t, time.Hour)
	if _, again := r.watch(far); again != tick {
		t.Fatal("the request made a second timer")
	}
	timer := r.timer
	r.free()
	if timer.Stop() {
		t.Fatal("free left the timer running")
	}
	select {
	case <-tick:
		t.Fatal("a stopped timer ended")
	default:
	}
}

// A deadline that something watches already is watched as any context is.
func TestWatchADeadlineThatWasAsked(t *testing.T) {
	r := requests.Get().(*request)
	defer r.free()
	l, _ := late(t, time.Hour)
	want := l.Done()
	if done, late := r.watch(l); done != want || late != nil || r.timed {
		t.Fatal("a deadline that is watched already got a timer")
	}
}

// awaited is a call that await waits for: its thread, with how many of the
// thread's calls were gone before, its request and what await returns.
type awaited struct {
	thread *thread
	gone   int32
	r      *request
	got    <-chan error
}

// awaiting starts await for a call of a thread of its own under ctx.
func awaiting(t *testing.T, tid int, ctx context.Context) awaited {
	t.Helper()
	e := &Engine{}
	th := e.newThread(tid, poolWorker, 0)
	t.Cleanup(func() { e.failCalls(th, true) })
	r := requests.Get().(*request)
	c := &r.call
	c.id, c.ctx, c.thread, c.release = 1, ctx, th, func() {}
	got := make(chan error, 1)
	a := awaited{thread: th, gone: th.box.gone.Load(), r: r, got: got}
	go func() {
		_, err := e.await(ctx, r, nil)
		got <- err
	}()
	return a
}

func returned(t *testing.T, got <-chan error) error {
	t.Helper()
	select {
	case err := <-got:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("await never returned")
		return nil
	}
}

// A request whose deadline is pending is answered without anybody asking
// its context, and ends at the deadline and with its parent as one whose
// context had a timer of its own.
func TestAwaitUnderAPendingDeadline(t *testing.T) {
	t.Run("answered in time", func(t *testing.T) {
		l, _ := late(t, time.Hour)
		a := awaiting(t, 21, l)
		a.r.call.resp <- &reply{meta: []byte("answered")}
		if err := returned(t, a.got); err != nil {
			t.Fatal(err)
		}
		if l.asked.Load() {
			t.Fatal("the context of a request that was answered in time was asked")
		}
	})
	// The loop answers a call with nothing when its context had ended before
	// PHP began it. await can see that answer first, and it is the context's
	// error then.
	t.Run("left before PHP began", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := requests.Get().(*request)
		r.call.release = func() {}
		if _, err := answered(ctx, r, nil, &reply{}); err != context.Canceled {
			t.Fatalf("the call of a client that left returned %v, want %v", err, context.Canceled)
		}
	})
	for name, tc := range map[string]struct {
		in     time.Duration
		cancel bool
		want   error
	}{
		"the deadline passes": {20 * time.Millisecond, false, context.DeadlineExceeded},
		"the parent ends":     {time.Hour, true, context.Canceled},
	} {
		t.Run(name, func(t *testing.T) {
			l, cancel := late(t, tc.in)
			a := awaiting(t, 22, l)
			if tc.cancel {
				cancel()
			}
			if err := returned(t, a.got); err != tc.want {
				t.Fatalf("await returned %v, want %v", err, tc.want)
			}
			// PHP still has the call: abandon sees it through.
			a.r.call.resp <- &reply{}
			for until := time.Now().Add(10 * time.Second); a.thread.box.gone.Load() != a.gone; time.Sleep(time.Millisecond) {
				if time.Now().After(until) {
					t.Fatal("the call that PHP answered late is still counted as gone")
				}
			}
		})
	}
}

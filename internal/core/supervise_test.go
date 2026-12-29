package core

import (
	"sync/atomic"
	"testing"
)

// A thread that dies answers for the calls it read. Those still queued wait
// for its replacement, unless the thread was retiring: then nothing will
// take them, and they are answered too.
func TestFailCalls(t *testing.T) {
	for _, tc := range []struct {
		name   string
		queued bool
		want   int
	}{{"crashed", false, 1}, {"retiring", true, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			e := &Engine{}
			th := e.newThread(0, poolWorker, 0)
			taken := &call{id: 1, thread: th, resp: make(chan *reply, 1)}
			waiting := &call{id: 2, thread: th, resp: make(chan *reply, 1)}
			t.Cleanup(func() { e.failCalls(th, true) })
			// begin lets go of the thread, as after acquire.
			th.sendMu.RLock()
			if err := th.begin(waiting, []byte("event"), nil); err != nil {
				t.Fatal(err)
			}
			th.calls[taken.id] = taken
			th.inflight.Store(2)

			if n := e.failCalls(th, tc.queued); n != tc.want {
				t.Errorf("failed %d calls, want %d", n, tc.want)
			}
			if len(taken.resp) != 1 || <-taken.resp != nil {
				t.Error("the call the thread took was not answered with nil")
			}
			if len(waiting.resp) == 1 != tc.queued {
				t.Errorf("the queued call was answered: %v, want %v", !tc.queued, tc.queued)
			}
			if left := th.inflight.Load(); left != int64(2-tc.want) {
				t.Errorf("%d calls in flight, want %d", left, 2-tc.want)
			}
			if left := len(th.calls); left != 2-tc.want {
				t.Errorf("%d calls left in the thread's table, want %d", left, 2-tc.want)
			}
			if n := len(th.queuedCalls()); n != 2-tc.want {
				t.Errorf("%d calls left in the thread's inbox, want %d", n, 2-tc.want)
			}
		})
	}
}

// A thread that nothing replaces answers for what is queued for it too, and
// takes no call from then on: another does while there is one.
func TestLoseAThread(t *testing.T) {
	e := &Engine{threadErrs: make(chan error, 1)}
	lost, other := e.newThread(0, poolWorker, 0), e.newThread(1, poolWorker, 1)
	t.Cleanup(func() { e.failCalls(other, true) })
	workers := make([]atomic.Pointer[thread], 2)
	workers[0].Store(lost)
	workers[1].Store(other)
	begin := func(id int64) (*call, *thread, error) {
		c := &call{id: id, resp: make(chan *reply, 1)}
		th, err := acquire(t.Context(), workers)
		if err != nil {
			return c, nil, err
		}
		th.inflight.Add(1)
		return c, th, th.begin(c, []byte("event"), nil)
	}
	queued, th, err := begin(1)
	if err != nil || th != lost {
		t.Fatalf("the first call went to %v: %v", th, err)
	}
	e.lose(lost, ErrRestartNeeded)
	if len(queued.resp) != 1 || <-queued.resp != nil {
		t.Error("the queued call was not answered with nil")
	}
	if err := <-e.threadErrs; err != ErrRestartNeeded {
		t.Errorf("reported %v", err)
	}
	for id := int64(2); id < 5; id++ {
		if _, th, err := begin(id); err != nil || th != other {
			t.Errorf("call %d went to %v: %v", id, th, err)
		}
	}
	e.lose(other, ErrRestartNeeded)
	if _, _, err := begin(5); err != ErrThreadStopped {
		t.Errorf("a call with no thread left: %v", err)
	}
	other.sendMu.RLock()
	if err := other.begin(&call{id: 6}, []byte("event"), nil); err != ErrThreadStopped {
		t.Errorf("a call for a slot whose thread is lost: %v", err)
	}
}

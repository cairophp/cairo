package core

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fullThread is a request thread whose inbox is full.
func fullThread() (*thread, []atomic.Pointer[thread]) {
	th := &thread{id: 0, box: &mailbox{}}
	th.box.pushed.Store(inboxSize)
	ts := make([]atomic.Pointer[thread], 1)
	ts[0].Store(th)
	return th, ts
}

// lineIsFree fails the test unless nobody holds the line any more.
func lineIsFree(t *testing.T) {
	t.Helper()
	select {
	case inboxLine <- struct{}{}:
		<-inboxLine
	default:
		t.Fatal("a call that returned still holds the line")
	}
}

// While another call looks for room, a call that waits does not look for
// itself: room that came is the first one's to find.
func TestOnlyTheFirstInLineLooksForRoom(t *testing.T) {
	th, ts := fullThread()
	inboxLine <- struct{}{} // another call is the first in line
	held := true
	t.Cleanup(func() {
		if held {
			<-inboxLine
		}
	})
	started, got := make(chan struct{}), make(chan *thread, 1)
	go func() {
		close(started)
		th, _ := acquire(context.Background(), ts)
		got <- th
	}()
	// Nothing shows that the call stands in the line, so it gets the time
	// of many looks to find the inbox full, and as long again to find the
	// room that then came, if it looked.
	<-started
	for _, full := range []int64{inboxSize, 0} {
		th.box.pushed.Store(full)
		select {
		case <-got:
			t.Fatal("a call looked for room while another was the first in line")
		case <-time.After(50 * inboxRetry):
		}
	}
	<-inboxLine
	held = false
	if (<-got) != th {
		t.Fatal("the call that came first in line did not get the thread")
	}
	th.sendMu.RUnlock()
	lineIsFree(t)
}

// Every call that waited gets a thread once there is room, one after the
// other, and the line is free again.
func TestEveryCallInLineGetsItsThread(t *testing.T) {
	th, ts := fullThread()
	const calls = 200
	var wg sync.WaitGroup
	var failed atomic.Int64
	for range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := acquire(context.Background(), ts)
			if err != nil || got != th {
				failed.Add(1)
				return
			}
			got.sendMu.RUnlock()
		}()
	}
	th.box.pushed.Store(0)
	wg.Wait()
	if n := failed.Load(); n != 0 {
		t.Fatalf("%d of %d calls got no thread", n, calls)
	}
	lineIsFree(t)
}

// A call whose context ends leaves the line, wherever it stood in it: the
// first gives its place to the next, and one behind it holds nothing.
func TestCallLeavesTheLineWithItsContext(t *testing.T) {
	th, ts := fullThread()
	firstCtx, leave := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	go func() {
		_, err := acquire(firstCtx, ts)
		firstErr <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); len(inboxLine) == 0; time.Sleep(inboxRetry) {
		if time.Now().After(deadline) {
			t.Fatal("no call became the first in line")
		}
	}

	behindCtx, cancel := context.WithTimeout(context.Background(), 3*inboxRetry)
	defer cancel()
	if got, err := acquire(behindCtx, ts); err != context.DeadlineExceeded {
		t.Fatalf("a call behind the first: thread %v, error %v", got, err)
	}

	next := make(chan *thread, 1)
	go func() {
		got, _ := acquire(context.Background(), ts)
		next <- got
	}()
	leave()
	if err := <-firstErr; err != context.Canceled {
		t.Fatalf("the first in line: error %v", err)
	}
	th.box.pushed.Store(0)
	if (<-next) != th {
		t.Fatal("the next in line did not get the thread")
	}
	th.sendMu.RUnlock()
	lineIsFree(t)
}

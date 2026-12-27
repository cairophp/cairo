package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

// startWaiters starts n callers that wait for a place of g, one after the other,
// and returns a channel that tells which of them got a place, in the order
// they got it.
func startWaiters(t *testing.T, g *gate, n int) <-chan int {
	t.Helper()
	got := make(chan int, n)
	for i := range n {
		go func() {
			if g.acquire(context.Background()) == nil {
				got <- i
			}
		}()
		// The next one comes after this one waits.
		for until := time.Now().Add(10 * time.Second); g.waits() != i+1; time.Sleep(time.Millisecond) {
			if time.Now().After(until) {
				t.Fatalf("waiter %d never waited", i)
			}
		}
	}
	return got
}

func (g *gate) waits() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for w := g.head; w != nil; w = w.next {
		n++
	}
	return n
}

func next(t *testing.T, got <-chan int) int {
	t.Helper()
	select {
	case i := <-got:
		return i
	case <-time.After(10 * time.Second):
		t.Fatal("no waiter got the place")
		return -1
	}
}

// A place goes to the oldest waiter, and once that one has waited past the
// policy's time to the newest, but for every fourth, which is the oldest's.
func TestGateOrder(t *testing.T) {
	for name, c := range map[string]struct {
		policy queuePolicy
		wait   time.Duration
		want   []int
	}{
		"oldest first":                   {queuePolicy{}, 0, []int{0, 1, 2}},
		"oldest first while it is young": {queuePolicy{newestAfter: time.Hour}, 0, []int{0, 1, 2}},
		"newest first once it is old":    {queuePolicy{newestAfter: 20 * time.Millisecond}, 40 * time.Millisecond, []int{2, 1, 0}},
		"with a share for the oldest":    {queuePolicy{newestAfter: 20 * time.Millisecond}, 40 * time.Millisecond, []int{8, 7, 6, 0, 5, 4, 3, 1, 2}},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGate(1, c.policy)
			if err := g.acquire(context.Background()); err != nil {
				t.Fatal(err)
			}
			got := startWaiters(t, g, len(c.want))
			time.Sleep(c.wait) // the oldest waiter grows old
			for _, want := range c.want {
				g.release()
				if i := next(t, got); i != want {
					t.Fatalf("waiter %d got the place, want %d", i, want)
				}
			}
			g.release()
			if g.free != 1 || g.waits() != 0 {
				t.Errorf("%d places free and %d waiters at the end, want 1 and 0", g.free, g.waits())
			}
		})
	}
}

// A waiter that leaves without a place takes one turn from the oldest: where
// clients give up, the oldest is the one that is about to. However many
// left, the oldest has its share again soon after.
func TestGateWaiterThatLeftTakesATurnFromTheOldest(t *testing.T) {
	g := newGate(1, queuePolicy{newestAfter: time.Millisecond})
	if err := g.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for range 10 * leftMost {
		if err := g.acquire(ended); !errors.Is(err, context.Canceled) {
			t.Fatalf("a waiter whose context ended got %v, want context.Canceled", err)
		}
	}
	const waiting = (leftMost + 2) * oldestEvery
	got := startWaiters(t, g, waiting)
	time.Sleep(5 * time.Millisecond) // the oldest waiter grows old
	for turn := 1; turn <= (leftMost+1)*oldestEvery; turn++ {
		want := waiting - turn
		if turn == (leftMost+1)*oldestEvery {
			want = 0 // the first of the oldest's turns that nobody took
		}
		g.release()
		if i := next(t, got); i != want {
			t.Fatalf("turn %d was waiter %d's, want %d", turn, i, want)
		}
	}
}

// A waiter leaves the list when its context ends or it has waited its
// longest, and no place is lost for it.
func TestGateWaiterLeaves(t *testing.T) {
	g := newGate(1, queuePolicy{maxWait: 30 * time.Millisecond})
	if err := g.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := g.acquire(context.Background()); !errors.Is(err, ErrOverloaded) {
		t.Errorf("a waiter past the longest wait got %v, want ErrOverloaded", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := g.acquire(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("a waiter whose context ended got %v, want context.Canceled", err)
	}
	if n := g.waits(); n != 0 {
		t.Errorf("%d waiters are left in the list", n)
	}
	g.release()
	if err := g.acquire(context.Background()); err != nil {
		t.Errorf("the place was lost: %v", err)
	}
}

// Many callers through a gate of a few places: never more inside than
// there are places, and every place comes back.
func TestGateHoldsItsCount(t *testing.T) {
	const places, callers = 3, 200
	g := newGate(places, queuePolicy{newestAfter: time.Microsecond, maxWait: 5 * time.Millisecond})
	inside := make(chan struct{}, places)
	done := make(chan struct{})
	for range callers {
		go func() {
			defer func() { done <- struct{}{} }()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Millisecond)
			defer cancel()
			if g.acquire(ctx) != nil {
				return
			}
			select {
			case inside <- struct{}{}:
			default:
				t.Error("more callers inside than places")
			}
			time.Sleep(100 * time.Microsecond)
			<-inside
			g.release()
		}()
	}
	for range callers {
		<-done
	}
	if g.free != places || g.waits() != 0 {
		t.Errorf("%d places free and %d waiters at the end, want %d and 0", g.free, g.waits(), places)
	}
}

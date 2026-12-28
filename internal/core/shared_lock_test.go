package core

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

func testLock(t *testing.T, permits int64) *sharedLock {
	t.Helper()
	return newSharedLock(permits)
}

func holder(t *testing.T) (uint64, *lockHolder) {
	t.Helper()
	id := newLockHolder()
	t.Cleanup(func() { lockHolderEnd(id) })
	return id, lockHolderOf(id)
}

// Many holders take and release permits, some giving up before they are
// served: no more permits are out than the lock has, and all come back.
func TestSharedLockNeverGivesMoreThanItHas(t *testing.T) {
	for _, permits := range []int64{1, 3} {
		l := testLock(t, permits)
		var out, most atomic.Int64
		var wg sync.WaitGroup
		for g := 0; g < 8; g++ {
			id, h := holder(t)
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 400; i++ {
					n := int64(1 + (g+i)%int(permits))
					ctx, cancel := context.WithCancel(context.Background())
					if i%7 == 0 {
						ctx, cancel = context.WithTimeout(context.Background(), 20*time.Microsecond)
					}
					state := l.acquire(ctx, n, id, h)
					cancel()
					if state != lockTaken {
						continue
					}
					if now := out.Add(n); now > most.Load() {
						most.Store(now)
					}
					out.Add(-n)
					if got := l.release(n, id, h, true); got != n {
						t.Errorf("release(%d) freed %d", n, got)
					}
				}
			}()
		}
		wg.Wait()
		if most.Load() > permits {
			t.Errorf("%d permits were out of a lock of %d", most.Load(), permits)
		}
		if l.free != permits || l.line.Len() != 0 || len(l.held) != 0 {
			t.Errorf("of %d permits %d are free, %d wait and %d hold some", permits, l.free, l.line.Len(), len(l.held))
		}
	}
}

// The waits are served in the order they came, and a wait for many holds
// back those behind it.
func TestSharedLockServesInOrder(t *testing.T) {
	l := testLock(t, 2)
	first, h := holder(t)
	if !l.try(2, first, h) {
		t.Fatal("a free lock gave no permits")
	}
	served := make(chan int, 3)
	for i, n := range []int64{2, 1, 1} {
		id, wh := holder(t)
		go func() {
			if l.acquire(context.Background(), n, id, wh) == lockTaken {
				served <- i
				l.release(n, id, wh, true)
			}
		}()
		waitForLine(t, l, i+1)
	}
	if l.try(1, first, h) {
		t.Error("try took a permit past those that wait")
	}
	l.release(1, first, h, true) // one free: the wait for two is first and holds the others back
	select {
	case i := <-served:
		t.Fatalf("wait %d was served with one permit free and a wait for two before it", i)
	case <-time.After(20 * time.Millisecond):
	}
	l.release(1, first, h, true)
	if got := <-served; got != 0 {
		t.Errorf("wait %d was served first, want 0", got)
	}
	<-served
	<-served
}

func waitForLine(t *testing.T, l *sharedLock, want int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Microsecond) {
		l.mu.Lock()
		n := l.line.Len()
		l.mu.Unlock()
		if n == want {
			return
		}
	}
	t.Fatalf("the line never had %d waits", want)
}

// A permit is its holder's: another holder releases none of it.
func TestSharedLockIsReleasedByItsHolder(t *testing.T) {
	l := testLock(t, 2)
	a, ha := holder(t)
	b, hb := holder(t)
	l.try(1, a, ha)
	if got := l.release(1, b, hb, true); got != 0 {
		t.Errorf("another holder released %d permits", got)
	}
	if got := l.release(2, a, ha, true); got != 0 {
		t.Errorf("a holder of one released %d for two", got)
	}
	if got := l.release(2, a, ha, false); got != 1 {
		t.Errorf("release of up to two freed %d, want 1", got)
	}
}

// A holder whose request ended has its permits released, its waits leave
// the line, and nothing is taken for it any more.
func TestSharedLockOfARequestThatEnded(t *testing.T) {
	l := testLock(t, 1)
	other := testLock(t, 1)
	gone := newLockHolder()
	hg := lockHolderOf(gone)
	next, hn := holder(t)
	l.try(1, gone, hg)
	other.try(1, next, hn)
	waited := make(chan int, 1)
	go func() { waited <- other.acquire(context.Background(), 1, gone, hg) }()
	waitForLine(t, other, 1)
	lockHolderEnd(gone)
	if !l.try(1, next, hn) {
		t.Error("the permit of a request that ended was not released")
	}
	other.release(1, next, hn, true)
	if got := <-waited; got != lockGone {
		t.Errorf("the wait of a request that ended ended as %d, want gone", got)
	}
	if other.free != 1 {
		t.Errorf("the lock has %d free permits after the wait of a request that ended, want 1", other.free)
	}
	if l.try(1, gone, hg) || other.acquire(context.Background(), 1, gone, hg) != lockGone {
		t.Error("a request that ended took a permit")
	}
	if _, ok := lockStep(lockTry, lockMutex, 0, 1, gone); ok {
		t.Error("a step was made for a holder that is gone")
	}
}

// A wait that its context ends leaves the line, and those behind it go on.
func TestSharedLockWaitEndsWithItsContext(t *testing.T) {
	l := testLock(t, 2)
	a, ha := holder(t)
	b, hb := holder(t)
	c, hc := holder(t)
	l.try(1, a, ha)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan int, 1)
	go func() { ended <- l.acquire(ctx, 2, b, hb) }()
	waitForLine(t, l, 1)
	behind := make(chan int, 1)
	go func() { behind <- l.acquire(context.Background(), 1, c, hc) }()
	waitForLine(t, l, 2)
	cancel()
	if got := <-ended; got != lockEnded {
		t.Errorf("the wait ended as %d, want ended", got)
	}
	if got := <-behind; got != lockTaken {
		t.Errorf("the wait behind it ended as %d, want taken", got)
	}
}

// A Once's value is stored once, and counted against the shared limits.
func TestSharedOnceKeepsItsFirstValue(t *testing.T) {
	l := testLock(t, 1)
	before := sharedUsed.Load()
	if out, status := l.once(nil, onceLoad, nil); status != mapDone || len(out) != 1 {
		t.Fatalf("a Once that has not run answered %v (status %d)", out, status)
	}
	first := []byte{1, 2, 3}
	l.once(nil, onceStore, first)
	l.once(nil, onceStore, []byte{9})
	out, _ := l.once(nil, onceLoad, nil)
	if len(out) < 3 || string(out[len(out)-3:]) != string(first) {
		t.Errorf("the Once has %v, want its first value %v", out, first)
	}
	if got := sharedUsed.Load() - before; got != int64(len(first)+entryOverhead) {
		t.Errorf("the value counts %d bytes, want %d", got, len(first)+entryOverhead)
	}
	sharedTake(-(len(first) + entryOverhead))

	// A function that ran for nothing (do()) leaves null, takes no room,
	// and a value that comes after it is not kept.
	ran := testLock(t, 1)
	before = sharedUsed.Load()
	ran.once(nil, onceDone, nil)
	ran.once(nil, onceStore, first)
	if out, _ := ran.once(nil, onceLoad, nil); string(out) != string(append(wire.AppendList(nil, 1), wire.AppendNull(nil)...)) {
		t.Errorf("a Once whose function returned nothing has %v", out)
	}
	if got := sharedUsed.Load() - before; got != 0 {
		t.Errorf("a Once with no value counts %d bytes", got)
	}
}

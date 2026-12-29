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
	id := newLockHolder(nil)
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
					if got := l.release(n, id, true); got != n {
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

// The waits in line are called in the order they came, and a wait for many
// holds back those behind it.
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
				l.release(n, id, true)
			}
		}()
		waitForLine(t, l, i+1)
	}
	if l.try(1, first, h) {
		t.Error("try took a permit past those that wait")
	}
	l.release(1, first, true) // one free: the wait for two is first and holds the others back
	select {
	case i := <-served:
		t.Fatalf("wait %d was served with one permit free and a wait for two before it", i)
	case <-time.After(20 * time.Millisecond):
	}
	l.release(1, first, true)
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
	b, _ := holder(t)
	l.try(1, a, ha)
	if got := l.release(1, b, true); got != 0 {
		t.Errorf("another holder released %d permits", got)
	}
	if got := l.release(2, a, true); got != 0 {
		t.Errorf("a holder of one released %d for two", got)
	}
	if got := l.release(2, a, false); got != 1 {
		t.Errorf("release of up to two freed %d, want 1", got)
	}
}

// A holder whose request ended has its permits released, its waits leave
// the line, and nothing is taken for it any more.
func TestSharedLockOfARequestThatEnded(t *testing.T) {
	l := testLock(t, 1)
	other := testLock(t, 1)
	gone := newLockHolder(nil)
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
	other.release(1, next, true)
	if got := <-waited; got != lockGone {
		t.Errorf("the wait of a request that ended ended as %d, want gone", got)
	}
	if other.free != 1 {
		t.Errorf("the lock has %d free permits after the wait of a request that ended, want 1", other.free)
	}
	if l.try(1, gone, hg) || other.acquire(context.Background(), 1, gone, hg) != lockGone {
		t.Error("a request that ended took a permit")
	}
	if _, ok := lockStep(0, lockTry, lockMutex, 0, 1, gone); ok {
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
	time.Sleep(2 * passFor)
	if !l.try(1, c, hc) {
		t.Fatal("a free permit was kept for a wait that nobody passed yet")
	}
	l.release(1, c, true) // the wait was passed for long enough
	if l.try(1, c, hc) {
		t.Error("a wait for two was passed again after passFor")
	}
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

// A thread has one place in the line however often it asks, and gives it up
// when it leaves or gets its permits.
func TestSharedLockHasOnePlaceForAThread(t *testing.T) {
	l := testLock(t, 1)
	a, ha := holder(t)
	b, hb := holder(t)
	l.try(1, a, ha)
	for range 3 {
		if l.want(1, 0, b, hb) {
			t.Fatal("a lock that is taken was given")
		}
	}
	waitForLine(t, l, 1)
	l.leave(b)
	waitForLine(t, l, 0)
	l.want(1, 0, b, hb)
	l.release(1, a, true)
	if !l.want(1, 0, b, hb) || l.line.Len() != 0 || len(l.threads) != 0 {
		t.Errorf("a thread that came for a free lock has it: %v, %d in line", l.held[b] == 1, l.line.Len())
	}
}

// A release leaves the lock to whoever comes first, for passFor: from then
// on it is kept for the thread that came and found it taken.
func TestSharedLockIsPassedForABoundedTime(t *testing.T) {
	l := testLock(t, 1)
	a, ha := holder(t)
	b, hb := holder(t)
	l.try(1, a, ha)
	l.want(1, 0, b, hb)
	l.release(1, a, true)
	if !l.try(1, a, ha) {
		t.Fatal("a free lock waited for a thread that is still on its way")
	}
	time.Sleep(2 * passFor)
	if l.want(1, 0, b, hb) {
		t.Fatal("a lock that is taken was given")
	}
	l.release(1, a, true)
	if l.try(1, a, ha) || l.want(1, 0, a, ha) {
		t.Error("a thread was passed after passFor")
	}
	if !l.want(1, 0, b, hb) {
		t.Error("the lock was not kept for the thread that waited")
	}
	l.release(1, b, true)
	if !l.want(1, 0, a, ha) || l.kept != 0 || l.line.Len() != 0 {
		t.Errorf("after both had it %d places are kept and %d wait", l.kept, l.line.Len())
	}
}

// A wait that is kept its permits and whose request ends leaves the line
// once: the next one that is passed is kept them as well.
func TestSharedLockForgetsAPlaceOnce(t *testing.T) {
	for range 50 {
		l := testLock(t, 1)
		a, ha := holder(t)
		gone := newLockHolder(nil)
		hg := lockHolderOf(gone)
		l.try(1, a, ha)
		ctx, cancel := context.WithCancel(context.Background())
		ended := make(chan int, 1)
		go func() { ended <- l.acquire(ctx, 1, gone, hg) }()
		waitForLine(t, l, 1)
		l.mu.Lock()
		w := l.line.Front().Value.(*lockWait)
		w.since = w.since.Add(-2 * passFor)
		l.keep(w)
		l.mu.Unlock()
		cancel()
		lockHolderEnd(gone)
		if got := <-ended; got == lockTaken {
			t.Fatal("a wait that is over took the lock")
		}
		if l.kept != 0 || l.line.Len() != 0 {
			t.Fatalf("%d places are kept and %d wait after the only one left", l.kept, l.line.Len())
		}
	}
}

// A holder that gives its permits back while it still waits for more has its
// place taken out of the line when its request ends.
func TestSharedLockWaitOfAHolderThatGaveBack(t *testing.T) {
	l := testLock(t, 2)
	a, ha := holder(t)
	gone := newLockHolder(nil)
	hg := lockHolderOf(gone)
	l.try(1, a, ha)
	l.try(1, gone, hg)
	ended := make(chan int, 1)
	go func() { ended <- l.acquire(context.Background(), 2, gone, hg) }()
	waitForLine(t, l, 1)
	l.release(1, gone, true)
	lockHolderEnd(gone)
	select {
	case got := <-ended:
		if got != lockGone {
			t.Errorf("the wait ended as %d, want gone", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait of a request that is over goes on")
	}
	if l.line.Len() != 0 {
		t.Errorf("%d wait after the only one left", l.line.Len())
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

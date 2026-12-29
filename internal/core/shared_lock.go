package core

/*
#include <stdint.h>
*/
import "C"

import (
	"container/list"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// What the PHP threads lock by a name: Cairo\Sync\Mutex::named(),
// Semaphore::named() and the lock of a Once::named(). The permits and the
// line of the threads that wait are here; which task of a thread holds how
// many, and which of its tasks wait, is the thread's own, in C
// (sync_semaphore.c).
//
// A thread stands in the line once, for the task of its that waited longest,
// and permits that are free are nobody's: a thread that waits is called when
// there are enough, and takes them when it comes, unless another was
// faster. Handed to it while it slept, a lock was held by nobody who ran for
// as long as the thread took to wake up, and every task that asked meanwhile
// joined the line, which so never ended: a lock that two threads wanted was
// passed on 28,000 times a second where one thread alone takes it 2.7
// million times. So that nobody is passed over for ever, a thread that came
// and found nothing after passFor has what is free kept for it, as Go's own
// Mutex does for a goroutine.
//
// A permit is released on the thread that took it, so Go knows whose every
// permit is: a PHP request that ends, by a fatal error too, has what it
// still holds released (lockHolderEnd), where a lock that nobody could
// release any more would stop every thread that asks for it.

// The kinds of lock, each with names of its own. Keep in sync with
// sync_semaphore.c and php/sync.php.
const (
	lockMutex = iota
	lockSemaphore
	lockOnce
	lockKinds
)

var locks [lockKinds]sharedTable[sharedLock]

// What goLock is asked to do. Keep in sync with sync_semaphore.c.
const (
	lockTry = iota
	lockWant
	lockLeave
	lockRelease
	lockReleaseUpTo
	lockAvailable
	lockNewHolder
	lockEndHolder
)

// How an acquire that waited ended.
const (
	lockTaken = iota
	lockEnded // its context ended first
	lockGone  // the PHP request that asked is over
)

// passFor is how long others may take permits past a thread that waits for
// some. Longer, and the threads take turns less often, each of which costs a
// wake-up; shorter, and none waits for long behind another thread's tasks.
const passFor = time.Millisecond

// lockHolder is a PHP request that takes shared permits: a thread's one
// request in fiber and isolated mode, each request in classic mode.
type lockHolder struct {
	thread *thread // nil in Go's own tests
	mu     sync.Mutex
	over   bool
	of     map[*sharedLock]struct{} // the locks it took permits of or waited for, of which it may still
}

// The holders by their ids, which a thread asks with every step on a lock:
// a sync.Map, so that the threads read it without a lock of their own.
var lockHolders struct {
	last atomic.Uint64
	all  sync.Map // uint64 => *lockHolder
}

func newLockHolder(t *thread) uint64 {
	id := lockHolders.last.Add(1)
	lockHolders.all.Store(id, &lockHolder{thread: t, of: map[*sharedLock]struct{}{}})
	return id
}

func lockHolderOf(id uint64) *lockHolder {
	h, _ := lockHolders.all.Load(id)
	found, _ := h.(*lockHolder)
	return found
}

// lockHolderEnd releases what holder id still holds and takes its waits out
// of the lines: its PHP request is over. From then on nothing is taken for
// it: an acquire that was on its way finds no holder.
func lockHolderEnd(id uint64) {
	found, _ := lockHolders.all.LoadAndDelete(id)
	h, _ := found.(*lockHolder)
	if h == nil {
		return
	}
	h.mu.Lock()
	h.over = true
	of := h.of
	h.of = nil
	h.mu.Unlock()
	for l := range of {
		l.mu.Lock()
		l.free += l.held[id]
		delete(l.held, id)
		for e := l.line.Front(); e != nil; {
			at := e
			e = e.Next()
			if w := at.Value.(*lockWait); w.id == id {
				l.remove(at)
				if w.ready != nil {
					w.wake() // the goroutine learns that it waits for nothing
				}
			}
		}
		l.unlockAndCall()
	}
}

// lockWait is a place in a lock's line: a PHP thread's, for the task of its
// that waited longest, or a goroutine's in acquire.
type lockWait struct {
	n      int64
	id     uint64
	holder *lockHolder
	ref    int64         // the lock's number for the thread (lockRef)
	ready  chan struct{} // the goroutine's, with room for one call; nil for a thread's
	since  time.Time
	called bool // told that there are permits, and not back yet
	kept   bool // came back to none after passFor: nobody passes it any more
}

// lockRef is a lock in the event that calls a thread for it.
func lockRef(kind, id int) int64 { return int64(kind)<<32 | int64(id) }

// wake calls the wait: there may be permits for it.
func (w *lockWait) wake() {
	if w.ready != nil {
		select {
		case w.ready <- struct{}{}:
		default:
		}
	} else if t := w.holder.thread; t != nil {
		_ = t.send(eventLock, w.ref, nil)
	}
}

type sharedLock struct {
	mu            sync.Mutex
	permits, free int64
	held          map[uint64]int64         // by holder
	line          list.List                // of *lockWait, the longest first
	threads       map[uint64]*list.Element // the threads' places in it, by holder
	kept          int                      // how many places have what is free kept for them

	// A Once's: whether its function has run, and what it returned, as
	// internal/wire's bytes.
	done  bool
	value []byte
}

func newSharedLock(permits int64) *sharedLock {
	return &sharedLock{permits: permits, free: permits, held: map[uint64]int64{}, threads: map[uint64]*list.Element{}}
}

// note has the holder's end find l: false when its request is over. With
// l.mu held.
func (l *sharedLock) note(h *lockHolder) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.over {
		return false
	}
	h.of[l] = struct{}{}
	return true
}

// room is how many permits the place at may take, or somebody who is not in
// the line (nil): what is free but for what is kept for the places before
// it. With l.mu held.
func (l *sharedLock) room(at *list.Element) int64 {
	room := l.free
	if l.kept == 0 {
		return room
	}
	for e := l.line.Front(); e != nil && e != at; e = e.Next() {
		if w := e.Value.(*lockWait); w.kept {
			room -= w.n
		}
	}
	return room
}

// take gives n permits to a holder, if there is room for them at its place
// (nil: it has none) and its request is not over. With l.mu held.
func (l *sharedLock) take(n int64, id uint64, h *lockHolder, at *list.Element) bool {
	if l.room(at) < n || !l.note(h) {
		return false
	}
	l.held[id] += n
	l.free -= n
	return true
}

// missed is a wait that came and found too few permits. With l.mu held.
func (l *sharedLock) missed(w *lockWait) {
	w.called = false
	l.keep(w)
}

// keep has what is free kept for w from now on, if others passed it for
// passFor. With l.mu held.
func (l *sharedLock) keep(w *lockWait) {
	if !w.kept && time.Since(w.since) >= passFor {
		w.kept = true
		l.kept++
	}
}

// remove takes a place out of the line, if it is there still: the end of the
// holder's request may have taken it out. With l.mu held.
func (l *sharedLock) remove(e *list.Element) {
	w := e.Value.(*lockWait)
	l.line.Remove(e)
	if w.kept {
		w.kept = false
		l.kept--
	}
	if l.threads[w.id] == e {
		delete(l.threads, w.id)
	}
}

// unlockAndCall unlocks l.mu, and calls the waits at the front of the line
// that what is free is enough for, each once until it comes. One that asks
// for more than is free holds back those behind it, so that it is not passed
// over for ever. The calls are made with l.mu unlocked: one can wake a
// thread, which is a system call.
func (l *sharedLock) unlockAndCall() {
	if l.free == 0 || l.line.Len() == 0 {
		l.mu.Unlock()
		return
	}
	var room [4]*lockWait
	call := room[:0]
	for e, left := l.line.Front(), l.free; e != nil && left > 0; e = e.Next() {
		w := e.Value.(*lockWait)
		if w.n > left {
			l.keep(w) // it is not called before there is enough, which others may take for ever
			break
		}
		left -= w.n
		if !w.called {
			w.called = true
			call = append(call, w)
		}
	}
	l.mu.Unlock()
	for _, w := range call {
		w.wake()
	}
}

// try takes n permits for somebody who has not waited, if they are free and
// not kept for a wait.
func (l *sharedLock) try(n int64, id uint64, h *lockHolder) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.take(n, id, h, nil)
}

// want takes n permits for the task of a thread that waited longest, or
// gives the thread a place in the line: it is called when there are some
// (eventLock), and asks again.
func (l *sharedLock) want(n, ref int64, id uint64, h *lockHolder) bool {
	l.mu.Lock()
	e := l.threads[id]
	if l.take(n, id, h, e) {
		if e != nil {
			l.remove(e)
		}
		l.unlockAndCall() // what is left may be enough for the next
		return true
	}
	if e != nil {
		w := e.Value.(*lockWait)
		w.n = n
		l.missed(w)
	} else if l.note(h) {
		l.threads[id] = l.line.PushBack(&lockWait{n: n, id: id, holder: h, ref: ref, since: time.Now()})
	}
	l.mu.Unlock()
	return false
}

// leave gives up the thread's place: none of its tasks waits any more.
func (l *sharedLock) leave(id uint64) {
	l.mu.Lock()
	if e := l.threads[id]; e != nil {
		l.remove(e)
	}
	l.unlockAndCall() // those behind it may fit now
}

// acquire takes n permits for a thread that waits for Go, and waits in line
// for them until ctx ends.
func (l *sharedLock) acquire(ctx context.Context, n int64, id uint64, h *lockHolder) int {
	w := &lockWait{n: n, id: id, holder: h, ready: make(chan struct{}, 1)}
	var e *list.Element
	for {
		l.mu.Lock()
		how := lockTaken
		if ctx.Err() != nil {
			how = lockEnded
		} else if !l.note(h) {
			how = lockGone
		} else if !l.take(n, id, h, e) {
			if e == nil {
				w.since = time.Now()
				e = l.line.PushBack(w)
			} else {
				l.missed(w)
			}
			l.mu.Unlock()
			select {
			case <-w.ready:
			case <-ctx.Done():
			}
			continue
		}
		if e != nil {
			l.remove(e)
		}
		l.unlockAndCall()
		return how
	}
}

// release frees up to n of the holder's permits: how many. With exact, all
// n or none.
func (l *sharedLock) release(n int64, id uint64, exact bool) int64 {
	l.mu.Lock()
	defer l.unlockAndCall()
	has := l.held[id]
	if has < n {
		if exact {
			return 0
		}
		n = has
	}
	if l.held[id] -= n; l.held[id] <= 0 {
		delete(l.held, id)
	}
	l.free += n
	return n
}

// lockStep is one step on a lock for the PHP thread that calls it: what
// it answers, and false for a lock, a holder or a step that is not there.
func lockStep(tid, what, kind, id int, n int64, holder uint64) (int64, bool) {
	switch what {
	case lockNewHolder:
		return int64(newLockHolder(engine.own(C.int(tid)))), true
	case lockEndHolder:
		lockHolderEnd(holder)
		return 0, true
	}
	if kind < 0 || kind >= lockKinds {
		return 0, false
	}
	l, err := locks[kind].at(id)
	if err != nil {
		return 0, false
	}
	if what == lockAvailable {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.free, true
	}
	if what == lockLeave {
		l.leave(holder)
		return 0, true
	}
	h := lockHolderOf(holder)
	if h == nil || n < 1 || n > l.permits {
		return 0, false
	}
	switch what {
	case lockWant:
		if l.want(n, lockRef(kind, id), holder, h) {
			return 1, true
		}
		return 0, true
	case lockTry:
		if l.try(n, holder, h) {
			return 1, true
		}
		return 0, true
	case lockRelease:
		return l.release(n, holder, true), true
	case lockReleaseUpTo:
		return l.release(n, holder, false), true
	}
	return 0, false
}

// goLock is lockStep for C (sync_semaphore.c), with nothing encoded either
// way: a lock that is free costs the call into Go and little else.
//
//export goLock
func goLock(tid, what, kind, id C.int, n C.int64_t, holder C.uint64_t, out *C.int64_t) C.int {
	answer, ok := lockStep(int(tid), int(what), int(kind), int(id), int64(n), uint64(holder))
	if !ok {
		return 0
	}
	*out = C.int64_t(answer)
	return 1
}

// A Once's steps through goShared, after a channel's. Keep in sync with
// php/sync.php.
const (
	onceLoad = iota + 32
	onceStore
	onceDone
)

// once is a step on the Once of lock id: a list of what its function
// returned once that has run and nothing before, the value stored as what
// it returned, or the note that it has run and returned nothing (which
// takes no room, so the limits never keep a do() from being the last).
func (l *sharedLock) once(out []byte, what int, value []byte) ([]byte, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch what {
	case onceLoad:
		if !l.done {
			return wire.AppendNull(out), mapDone
		}
		return append(wire.AppendList(out, 1), l.value...), mapDone
	case onceStore:
		if len(value) == 0 {
			return out, mapUnknown
		}
		if l.done {
			return wire.AppendBool(out, false), mapDone
		}
		if _, status := reserve("", value); status != mapDone {
			return out, status
		}
		l.done, l.value = true, append([]byte(nil), value...)
		return wire.AppendBool(out, true), mapDone
	case onceDone:
		if !l.done {
			l.done, l.value = true, wire.AppendNull(nil)
		}
		return wire.AppendNull(out), mapDone
	}
	return out, mapUnknown
}

func init() {
	// The first thread to ask for a name sets the permits; another that
	// asks with a different number is told which it is.
	RegisterOp("sync.lock.named", func(_ context.Context, payload []byte) (any, error) {
		var in struct {
			Name    string `json:"name"`
			Kind    int    `json:"kind"`
			Permits int64  `json:"permits"`
		}
		if err := wire.Unmarshal(payload, &in); err != nil {
			return nil, err
		}
		if in.Kind < 0 || in.Kind >= lockKinds || in.Permits < 1 || (in.Kind != lockSemaphore && in.Permits != 1) {
			return nil, errors.New("no such kind of shared lock, or no such number of permits")
		}
		id, limit := locks[in.Kind].named(in.Name, func() *sharedLock { return newSharedLock(in.Permits) })
		if limit != "" {
			return limited(limit), nil
		}
		if l, _ := locks[in.Kind].at(id); l.permits != in.Permits {
			return map[string]any{"permits": l.permits}, nil
		}
		return id, nil
	})
	// The wait for permits that are not free: its fiber's, under the
	// context that is current there.
	RegisterTakingOp("sync.lock.acquire", func(ctx context.Context, payload []byte) (any, error) {
		var in struct {
			Kind   int    `json:"kind"`
			ID     int    `json:"id"`
			N      int64  `json:"n"`
			Holder uint64 `json:"holder"`
		}
		if err := wire.Unmarshal(payload, &in); err != nil {
			return nil, err
		}
		if in.Kind < 0 || in.Kind >= lockKinds {
			return nil, errSharedID
		}
		l, err := locks[in.Kind].at(in.ID)
		if err != nil {
			return nil, err
		}
		h := lockHolderOf(in.Holder)
		if h == nil || in.N < 1 || in.N > l.permits {
			return nil, errors.New("no such holder of shared locks, or no such number of permits")
		}
		switch l.acquire(ctx, in.N, in.Holder, h) {
		case lockTaken:
			return true, nil
		case lockEnded:
			return nil, ctx.Err()
		}
		return false, nil
	})
}

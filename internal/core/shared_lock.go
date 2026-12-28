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

	"github.com/cairophp/cairo/internal/wire"
)

// What the PHP threads lock by a name: Cairo\Sync\Mutex::named(),
// Semaphore::named() and the lock of a Once::named(). The permits and the
// order of those that wait are here; which task of a thread holds how many
// is the thread's own, in C (sync_semaphore.c).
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

// lockHolder is a PHP request that takes shared permits: a thread's one
// request in fiber and isolated mode, each request in classic mode.
type lockHolder struct {
	mu   sync.Mutex
	over bool
	of   map[*sharedLock]struct{} // the locks it holds permits of
}

// The holders by their ids, which a thread asks with every step on a lock:
// a sync.Map, so that the threads read it without a lock of their own.
var lockHolders struct {
	last atomic.Uint64
	all  sync.Map // uint64 => *lockHolder
}

func newLockHolder() uint64 {
	id := lockHolders.last.Add(1)
	lockHolders.all.Store(id, &lockHolder{of: map[*sharedLock]struct{}{}})
	return id
}

func lockHolderOf(id uint64) *lockHolder {
	h, _ := lockHolders.all.Load(id)
	found, _ := h.(*lockHolder)
	return found
}

// lockHolderEnd releases what holder id still holds: its PHP request is
// over. From then on nothing is taken for it: an acquire that was on its
// way finds no holder.
func lockHolderEnd(id uint64) {
	found, _ := lockHolders.all.LoadAndDelete(id)
	h, _ := found.(*lockHolder)
	if h == nil {
		return
	}
	h.mu.Lock()
	h.over = true
	held := h.of
	h.of = nil
	h.mu.Unlock()
	for l := range held {
		l.mu.Lock()
		if n := l.held[id]; n > 0 {
			delete(l.held, id)
			l.free += n
			l.grant()
		}
		l.mu.Unlock()
	}
}

// lockWait is an acquire that waits, in its lock's line.
type lockWait struct {
	n       int64
	id      uint64
	holder  *lockHolder
	ready   chan struct{} // closed once it is out of the line
	granted bool
}

type sharedLock struct {
	mu            sync.Mutex
	permits, free int64
	held          map[uint64]int64 // by holder
	line          list.List        // of *lockWait, the longest first

	// A Once's: whether its function has run, and what it returned, as
	// internal/wire's bytes.
	done  bool
	value []byte
}

func newSharedLock(permits int64) *sharedLock {
	return &sharedLock{permits: permits, free: permits, held: map[uint64]int64{}}
}

// take gives n free permits to a holder, unless its request is over. With
// l.mu held.
func (l *sharedLock) take(n int64, id uint64, h *lockHolder) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.over {
		return false
	}
	h.of[l] = struct{}{}
	l.held[id] += n
	l.free -= n
	return true
}

// grant gives the waits at the front their permits while these are free,
// in the order they came: one that asks for more than is free holds back
// those behind it, so that it is not passed over for ever. With l.mu held.
func (l *sharedLock) grant() {
	for e := l.line.Front(); e != nil; e = l.line.Front() {
		w := e.Value.(*lockWait)
		if w.n > l.free {
			if !w.holder.isOver() {
				return
			}
		} else if l.take(w.n, w.id, w.holder) {
			w.granted = true
		}
		// It has its permits, or its request is over and it waits for nothing.
		l.line.Remove(e)
		close(w.ready)
	}
}

func (h *lockHolder) isOver() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.over
}

// try takes n permits if they are free and nobody waits for any.
func (l *sharedLock) try(n int64, id uint64, h *lockHolder) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.free >= n && l.line.Len() == 0 && l.take(n, id, h)
}

// acquire takes n permits, and waits in line for them until ctx ends.
func (l *sharedLock) acquire(ctx context.Context, n int64, id uint64, h *lockHolder) int {
	l.mu.Lock()
	if l.free >= n && l.line.Len() == 0 {
		took := l.take(n, id, h)
		l.mu.Unlock()
		if !took {
			return lockGone
		}
		return lockTaken
	}
	w := &lockWait{n: n, id: id, holder: h, ready: make(chan struct{})}
	e := l.line.PushBack(w)
	l.mu.Unlock()
	select {
	case <-w.ready:
	case <-ctx.Done():
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-w.ready:
	default:
		l.line.Remove(e)
		l.grant() // those behind a wait that is over may fit now
		return lockEnded
	}
	switch {
	case !w.granted:
		return lockGone
	case ctx.Err() != nil:
		// Granted as its context ended: its fiber is told of the end, so
		// nobody would release them. Unless its request ended meanwhile,
		// which released them.
		if n = min(n, l.held[id]); n > 0 {
			l.giveBack(n, id, h)
		}
		return lockEnded
	}
	return lockTaken
}

// giveBack frees n of the permits that the holder has. With l.mu held.
func (l *sharedLock) giveBack(n int64, id uint64, h *lockHolder) {
	if l.held[id] -= n; l.held[id] <= 0 {
		delete(l.held, id)
		h.mu.Lock()
		delete(h.of, l)
		h.mu.Unlock()
	}
	l.free += n
	l.grant()
}

// release frees up to n of the holder's permits: how many. With exact, all
// n or none.
func (l *sharedLock) release(n int64, id uint64, h *lockHolder, exact bool) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	has := l.held[id]
	if has < n {
		if exact {
			return 0
		}
		n = has
	}
	if n > 0 {
		l.giveBack(n, id, h)
	}
	return n
}

// lockStep is one step on a lock for the PHP thread that calls it: what
// it answers, and false for a lock, a holder or a step that is not there.
func lockStep(what, kind, id int, n int64, holder uint64) (int64, bool) {
	switch what {
	case lockNewHolder:
		return int64(newLockHolder()), true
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
	h := lockHolderOf(holder)
	if h == nil || n < 1 || n > l.permits {
		return 0, false
	}
	switch what {
	case lockTry:
		if l.try(n, holder, h) {
			return 1, true
		}
		return 0, true
	case lockRelease:
		return l.release(n, holder, h, true), true
	case lockReleaseUpTo:
		return l.release(n, holder, h, false), true
	}
	return 0, false
}

// goLock is lockStep for C (sync_semaphore.c), with nothing encoded either
// way: a lock that is free costs the call into Go and little else.
//
//export goLock
func goLock(what, kind, id C.int, n C.int64_t, holder C.uint64_t, out *C.int64_t) C.int {
	answer, ok := lockStep(int(what), int(kind), int(id), int64(n), uint64(holder))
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
	waits("sync.lock.acquire", func(ctx context.Context, payload []byte) (any, string) {
		var in struct {
			Kind   int    `json:"kind"`
			ID     int    `json:"id"`
			N      int64  `json:"n"`
			Holder uint64 `json:"holder"`
		}
		if err := wire.Unmarshal(payload, &in); err != nil {
			return nil, err.Error()
		}
		if in.Kind < 0 || in.Kind >= lockKinds {
			return nil, errSharedID.Error()
		}
		l, err := locks[in.Kind].at(in.ID)
		if err != nil {
			return nil, err.Error()
		}
		h := lockHolderOf(in.Holder)
		if h == nil || in.N < 1 || in.N > l.permits {
			return nil, "no such holder of shared locks, or no such number of permits"
		}
		switch l.acquire(ctx, in.N, in.Holder, h) {
		case lockTaken:
			return true, ""
		case lockEnded:
			return nil, CtxError(ctx)
		}
		return false, ""
	})
}

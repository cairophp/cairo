package core

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/cairophp/cairo/internal/wire"
)

// What PHP threads share by a name: Cairo\Sync\Atomic and Cairo\Sync\Map
// (shared_atomic.go, shared_map.go). A PHP thread has its own memory, so a value that all
// threads see lives here, in Go's, under a name that every thread asks
// with. PHP gets a number for the name once and calls by it.
//
// Go's memory is outside PHP's memory_limit, so everything here has a
// bound: how many names a kind has, how large one value is, and how much
// all the values take together. An app sets them with App::sharedLimits()
// (cairo.yml's shared:), which the first call of a process decides: every
// thread runs server.php, and a reload that names other limits is another
// declaration, which the engine refuses or restarts for.
const (
	sharedName = 255 // bytes of a name

	// What a result says of a limit, for the exception PHP throws.
	limitNames    = "names"
	limitNameSize = "name"
)

var (
	sharedNames atomic.Int64 // names of one kind
	sharedEntry atomic.Int64 // bytes of one value, with its key
	sharedInAll atomic.Int64 // bytes of all values
	sharedSet   atomic.Bool  // an app named its limits
)

func init() {
	sharedNames.Store(1024)
	sharedEntry.Store(1 << 20)
	sharedInAll.Store(64 << 20)
	RegisterOp("sync.limits", func(_ context.Context, payload []byte) (any, error) {
		var in struct {
			Names  int64 `json:"names"`
			Value  int64 `json:"value"`
			Memory int64 `json:"memory"`
		}
		if err := wire.Unmarshal(payload, &in); err != nil {
			return nil, err
		}
		return nil, setSharedLimits(in.Names, in.Value, in.Memory)
	})
}

// The bounds of the limits themselves. A list of names is copied for each
// new one, and a value's length crosses as an int.
const (
	mostNames  = 1 << 16
	leastEntry = 1 << 10
	mostEntry  = 1 << 30
	leastInAll = 1 << 20
)

// setSharedLimits sets the limits that are not 0, for the first caller of
// the process.
func setSharedLimits(names, entry, inAll int64) error {
	if names < 0 || names > mostNames || (entry != 0 && (entry < leastEntry || entry > mostEntry)) || (inAll != 0 && inAll < leastInAll) {
		return errors.New("a shared limit is out of range")
	}
	if !sharedSet.CompareAndSwap(false, true) {
		return nil
	}
	for _, set := range []struct {
		limit *atomic.Int64
		to    int64
	}{{&sharedNames, names}, {&sharedEntry, entry}, {&sharedInAll, inAll}} {
		if set.to != 0 {
			set.limit.Store(set.to)
		}
	}
	return nil
}

var errSharedID = errors.New("no such shared object")

// sharedTable has the objects of one kind: by name for the thread that asks
// for one, by number for every call after that. Nothing is ever removed, so
// a number stays good for the life of the process. A call reads the list
// with no lock: a new name makes a new list.
type sharedTable[T any] struct {
	mu     sync.Mutex
	byName map[string]int
	all    atomic.Pointer[[]*T]
}

// named is the number of the object called name, made with create when the
// name is new. limit is what was in the way, or "".
func (t *sharedTable[T]) named(name string, create func() *T) (id int, limit string) {
	if name == "" || len(name) > sharedName {
		return 0, limitNameSize
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if id, ok := t.byName[name]; ok {
		return id, ""
	}
	var all []*T
	if have := t.all.Load(); have != nil {
		all = *have
	}
	if int64(len(all)) >= sharedNames.Load() {
		return 0, limitNames
	}
	if t.byName == nil {
		t.byName = map[string]int{}
	}
	grown := append(all[:len(all):len(all)], create())
	t.all.Store(&grown)
	t.byName[name] = len(all)
	return len(all), ""
}

// at is the object with the number id, which PHP code can make up.
func (t *sharedTable[T]) at(id int) (*T, error) {
	all := t.all.Load()
	if all == nil || id < 0 || id >= len(*all) {
		return nil, errSharedID
	}
	return (*all)[id], nil
}

// sharedUsed is how many bytes the shared values take: those of the maps'
// keys and values.
var sharedUsed atomic.Int64

// sharedTake counts n bytes more (or fewer, when n is negative) and says
// whether there was room for them.
func sharedTake(n int) bool {
	if n <= 0 {
		sharedUsed.Add(int64(n))
		return true
	}
	// Looked at first and then counted: bytes that are counted and taken
	// back would be in the way of a smaller value that has room.
	for {
		used := sharedUsed.Load()
		if used+int64(n) > sharedInAll.Load() {
			return false
		}
		if sharedUsed.CompareAndSwap(used, used+int64(n)) {
			return true
		}
	}
}

// limited is the result of a call that a limit was in the way of.
func limited(what string) map[string]any { return map[string]any{"limit": what} }

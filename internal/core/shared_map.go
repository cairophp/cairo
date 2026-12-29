package core

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/cairophp/cairo/internal/wire"
)

// Cairo\Sync\Map: a map that every PHP thread reads and writes, on Go's
// sync.Map. A key and a value are the bytes PHP sent (internal/wire's form
// of a scalar, or of PHP's serialized text for anything else): Go keeps
// and compares them and never reads them.

// entryOverhead is what an entry counts for beside its bytes.
const entryOverhead = 64

type sharedMap struct {
	entries sync.Map // string (a key's bytes) to string (a value's)
	count   atomic.Int64
}

var maps sharedTable[sharedMap]

// What goShared is asked to do on a map, and how a call ended. Keep in
// sync with Cairo\Sync\Map (php/shared.php) and shared_call.c.
const (
	mapLoad = iota
	mapStore
	mapLoadOrStore
	mapDelete
	mapCompareAndSwap
	mapCompareAndDelete
	mapAll
	mapClear
	mapCount

	mapDone      = 0
	mapUnknown   = 1 // no such map or channel, or no such step
	mapTooLarge  = 2 // the value with its key is past the limit for one
	mapNoRoomFor = 3 // the server's shared values are at their limit
)

func entrySize(key, value string) int { return len(key) + len(value) + entryOverhead }

// found appends a value for PHP: a list of the one value, which tells a
// value that is null from no value, which is null.
func found(out []byte, value any, ok bool) []byte {
	if !ok {
		return wire.AppendNull(out)
	}
	return append(wire.AppendList(out, 1), value.(string)...)
}

// reserve takes the room that key with value would need, before it is
// stored: what a call did not use of it, it gives back.
func reserve(key string, value []byte) (size, status int) {
	size = len(key) + len(value) + entryOverhead
	if int64(size) > sharedEntry.Load() {
		return 0, mapTooLarge
	}
	if !sharedTake(size) {
		return 0, mapNoRoomFor
	}
	return size, mapDone
}

// gone is the end of a call that took key's entry out.
func (m *sharedMap) gone(key string, old any) {
	sharedTake(-entrySize(key, old.(string)))
	m.count.Add(-1)
}

// replace puts value where key has old, and says whether it did: another
// value can be there by now. It takes room for what value has more than
// old, so a map at the limit can still replace a value by one of its size.
func (m *sharedMap) replace(key, old string, value []byte) (replaced bool, status int) {
	if int64(len(key)+len(value)+entryOverhead) > sharedEntry.Load() {
		return false, mapTooLarge
	}
	more := len(value) - len(old)
	if more > 0 && !sharedTake(more) {
		return false, mapNoRoomFor
	}
	replaced = m.entries.CompareAndSwap(key, old, string(value))
	if replaced && more < 0 {
		sharedTake(more)
	}
	if !replaced && more > 0 {
		sharedTake(-more)
	}
	return replaced, mapDone
}

// store sets key's value: the one before, as found() has it. It goes
// round again when another thread changed the key meanwhile, so the room
// it counts is always that of what it replaced.
func (m *sharedMap) store(out []byte, key string, value []byte) ([]byte, int) {
	for {
		old, ok := m.entries.Load(key)
		if ok {
			replaced, status := m.replace(key, old.(string), value)
			if status != mapDone {
				return out, status
			}
			if replaced {
				return found(out, old, true), mapDone
			}
			continue
		}
		size, status := reserve(key, value)
		if status != mapDone {
			return out, status
		}
		if _, loaded := m.entries.LoadOrStore(key, string(value)); !loaded {
			m.count.Add(1)
			return found(out, nil, false), mapDone
		}
		sharedTake(-size)
	}
}

// loadOrStore stores value where key has none: the one that was there,
// which takes no room.
func (m *sharedMap) loadOrStore(out []byte, key string, value []byte) ([]byte, int) {
	if have, ok := m.entries.Load(key); ok {
		return found(out, have, true), mapDone
	}
	size, status := reserve(key, value)
	if status != mapDone {
		return out, status
	}
	have, loaded := m.entries.LoadOrStore(key, string(value))
	if loaded {
		sharedTake(-size)
	} else {
		m.count.Add(1)
	}
	return found(out, have, loaded), mapDone
}

func (m *sharedMap) compareAndSwap(out []byte, key string, old, value []byte) ([]byte, int) {
	swapped, status := m.replace(key, unsafe.String(unsafe.SliceData(old), len(old)), value)
	if status != mapDone {
		return out, status
	}
	return wire.AppendBool(out, swapped), mapDone
}

func (m *sharedMap) remove(out []byte, key string) []byte {
	old, loaded := m.entries.LoadAndDelete(key)
	if loaded {
		m.gone(key, old)
	}
	return found(out, old, loaded)
}

func (m *sharedMap) compareAndDelete(out []byte, key string, old []byte) []byte {
	deleted := m.entries.CompareAndDelete(key, unsafe.String(unsafe.SliceData(old), len(old)))
	if deleted {
		sharedTake(-(len(key) + len(old) + entryOverhead))
		m.count.Add(-1)
	}
	return wire.AppendBool(out, deleted)
}

// all appends every key and value, one after the other, each as it was at
// some moment of the call. The list's length is known only once it is
// written, so it is written into its place then.
func (m *sharedMap) all(out []byte) []byte {
	head := len(out)
	out = wire.AppendList(out, 0)
	body, n := len(out), 0
	m.entries.Range(func(key, value any) bool {
		out = append(append(out, key.(string)...), value.(string)...)
		n += 2
		return true
	})
	copy(out[head:body], wire.AppendList(nil, n))
	return out
}

// clear takes every entry out one by one, so each gives back its own room:
// an entry stored meanwhile stays, and stays counted.
func (m *sharedMap) clear() {
	m.entries.Range(func(key, value any) bool {
		if m.entries.CompareAndDelete(key, value) {
			m.gone(key.(string), value)
		}
		return true
	})
}

// do is one step on the map. key, a and b are the caller's bytes, which
// are gone after the call: a step that stores keeps copies of them, and
// the others only look with them.
func (m *sharedMap) do(out []byte, what int, key string, a, b []byte) ([]byte, int) {
	if what < 0 {
		return out, mapUnknown
	}
	if what < mapAll && (key == "" || (takes[what] > 0 && len(a) == 0) || (takes[what] > 1 && len(b) == 0)) {
		return out, mapUnknown
	}
	switch what {
	case mapLoad:
		value, ok := m.entries.Load(key)
		return found(out, value, ok), mapDone
	case mapStore:
		return m.store(out, strings.Clone(key), a)
	case mapLoadOrStore:
		return m.loadOrStore(out, strings.Clone(key), a)
	case mapDelete:
		return m.remove(out, key), mapDone
	case mapCompareAndSwap:
		return m.compareAndSwap(out, strings.Clone(key), a, b)
	case mapCompareAndDelete:
		return m.compareAndDelete(out, key, a), mapDone
	case mapAll:
		return m.all(out), mapDone
	case mapClear:
		m.clear()
		return wire.AppendNull(out), mapDone
	case mapCount:
		// The count follows a store by a moment, so it can be one short of zero.
		return wire.AppendInt(out, max(m.count.Load(), 0)), mapDone
	}
	return out, mapUnknown
}

// takes is how many values a step with a key takes beside it.
var takes = [mapAll]int{mapStore: 1, mapLoadOrStore: 1, mapCompareAndSwap: 2, mapCompareAndDelete: 1}

func init() {
	RegisterOp("sync.map.named", func(_ context.Context, payload []byte) (any, error) {
		var in struct {
			Name string `json:"name"`
		}
		if err := wire.Unmarshal(payload, &in); err != nil {
			return nil, err
		}
		id, limit := maps.named(in.Name, func() *sharedMap { return new(sharedMap) })
		if limit != "" {
			return limited(limit), nil
		}
		return id, nil
	})
}

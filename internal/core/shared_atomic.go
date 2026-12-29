package core

/*
#include <stdint.h>
*/
import "C"

import (
	"context"
	"errors"
	"math"
	"sync/atomic"

	"github.com/cairophp/cairo/internal/wire"
)

// Cairo\Sync\Atomic: an integer, a float or a bool that every PHP thread
// reads and writes, on Go's atomic.Int64. A float is its bits there, and a
// bool is 0 or 1.

// sharedAtomic is one of them: what it holds was decided by the first
// thread that asked for its name.
type sharedAtomic struct {
	bits atomic.Int64
	kind int
}

const (
	atomicInt = iota
	atomicFloat
	atomicBool
	atomicKinds
)

var atomics sharedTable[sharedAtomic]

// What goAtomic is asked to do, in the low four bits of the step; the bits
// above them are what the caller takes the atomic to hold. Keep in sync
// with Cairo\Sync\Atomic (php/atomic.php) and shared_call.c.
const (
	atomicLoad = iota
	atomicStore
	atomicAdd
	atomicSwap
	atomicCompareAndSwap
)

// goAtomic does one step on atomic id for the PHP thread that calls it
// (cairo_atomic() in shared_call.c), with nothing encoded either way: a
// counter that a request adds to costs the call into Go and little else.
// It answers through out, and returns 0 for a number that is no atomic's,
// an atomic that holds another kind than the caller says, or a step it
// does not know.
//
//export goAtomic
func goAtomic(what, id C.int, a, b C.int64_t, out *C.int64_t) C.int {
	answer, ok := atomicStep(int(what), int(id), int64(a), int64(b))
	if !ok {
		return 0
	}
	*out = C.int64_t(answer)
	return 1
}

// atomicStep is the step: what it answers (the value, the one before, 1
// for a swap that was made), or 0 for a store. The values are the bits of
// what the atomic holds.
func atomicStep(what, id int, a, b int64) (int64, bool) {
	n, err := atomics.at(id)
	if err != nil || what>>4 != n.kind {
		return 0, false
	}
	switch what & 15 {
	case atomicLoad:
		return n.bits.Load(), true
	case atomicStore:
		n.bits.Store(a)
		return 0, true
	case atomicAdd:
		switch n.kind {
		case atomicInt:
			return n.bits.Add(a), true
		case atomicFloat:
			return n.addFloat(a), true
		}
	case atomicSwap:
		return n.bits.Swap(a), true
	case atomicCompareAndSwap:
		if n.bits.CompareAndSwap(a, b) {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// addFloat adds the float whose bits delta is: the bits of the sum. No
// CPU adds to a float in memory in one step, so it tries until no other
// thread wrote in between.
func (n *sharedAtomic) addFloat(delta int64) int64 {
	for {
		was := n.bits.Load()
		sum := int64(math.Float64bits(math.Float64frombits(uint64(was)) + math.Float64frombits(uint64(delta))))
		if n.bits.CompareAndSwap(was, sum) {
			return sum
		}
	}
}

func init() {
	// The first thread to ask for a name sets what it holds and the value
	// it starts with: kind -1 asks for whatever it holds, an int if new.
	RegisterOp("sync.atomic.named", func(_ context.Context, payload []byte) (any, error) {
		var in struct {
			Name  string  `json:"name"`
			Kind  int     `json:"kind"`
			Int   int64   `json:"int"`
			Float float64 `json:"float"`
		}
		if err := wire.Unmarshal(payload, &in); err != nil {
			return nil, err
		}
		if in.Kind < -1 || in.Kind >= atomicKinds {
			return nil, errors.New("sync.atomic.named: no such kind")
		}
		id, limit := atomics.named(in.Name, func() *sharedAtomic {
			n := &sharedAtomic{kind: max(in.Kind, atomicInt)}
			switch n.kind {
			case atomicFloat:
				n.bits.Store(int64(math.Float64bits(in.Float)))
			case atomicBool:
				if in.Int != 0 {
					n.bits.Store(1)
				}
			default:
				n.bits.Store(in.Int)
			}
			return n
		})
		if limit != "" {
			return limited(limit), nil
		}
		n, err := atomics.at(id)
		if err != nil {
			return nil, err
		}
		return []int{id, n.kind}, nil
	})
}

package core

/*
#include <stdint.h>
*/
import "C"

import (
	"context"
	"sync/atomic"

	"github.com/cairophp/cairo/internal/wire"
)

// Cairo\Sync\Atomic: an integer that every PHP thread reads and writes, on
// Go's atomic.Int64.

var atomics sharedTable[atomic.Int64]

// What goAtomic is asked to do. Keep in sync with Cairo\Sync\Atomic
// (php/shared.php).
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
// It answers through out, and returns 0 for a number that is no atomic's
// or a step it does not know.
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
// for a swap that was made), or 0 for a store.
func atomicStep(what, id int, a, b int64) (int64, bool) {
	n, err := atomics.at(id)
	if err != nil {
		return 0, false
	}
	switch what {
	case atomicLoad:
		return n.Load(), true
	case atomicStore:
		n.Store(a)
		return 0, true
	case atomicAdd:
		return n.Add(a), true
	case atomicSwap:
		return n.Swap(a), true
	case atomicCompareAndSwap:
		if n.CompareAndSwap(a, b) {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func init() {
	// The first thread to ask for a name sets the value it starts with.
	RegisterOp("sync.atomic.named", func(_ context.Context, payload []byte) (any, error) {
		var in struct {
			Name  string `json:"name"`
			Value int64  `json:"value"`
		}
		if err := wire.Unmarshal(payload, &in); err != nil {
			return nil, err
		}
		id, limit := atomics.named(in.Name, func() *atomic.Int64 {
			n := new(atomic.Int64)
			n.Store(in.Value)
			return n
		})
		if limit != "" {
			return limited(limit), nil
		}
		return id, nil
	})
}

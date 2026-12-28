package sapi

/*
#include "owned.h"
*/
import "C"

import (
	"sync"
	"sync/atomic"
)

// What an operation opened for PHP and keeps here (a connection, a
// listener, a stream) is closed by the destructor of the object that has
// its id. PHP runs no destructor after a fatal error, and an operation can
// succeed for a thread that is gone: so whatever is opened has an owner, the
// PHP request it was opened in, and what that still has when it is over is
// closed then.

func init() { registerC(&C.cairo_owned) }

type owner struct {
	mu   sync.Mutex
	over bool
	has  map[*owned]struct{}
}

type owned struct{ end func() }

// The owners by their numbers, which are never used again.
var owners struct {
	last atomic.Uint64
	all  sync.Map // uint64 -> *owner
}

//export goOwnerBegin
func goOwnerBegin() C.uint64_t {
	id := owners.last.Add(1)
	owners.all.Store(id, &owner{has: map[*owned]struct{}{}})
	return C.uint64_t(id)
}

//export goOwnerEnd
func goOwnerEnd(id C.uint64_t) { endOwner(uint64(id)) }

func endOwner(id uint64) {
	v, ok := owners.all.LoadAndDelete(id)
	if !ok {
		return
	}
	o := v.(*owner)
	o.mu.Lock()
	o.over = true
	has := o.has
	o.mu.Unlock()
	if len(has) > 0 {
		go func() { // a TLS connection says goodbye to its peer, which can take a while
			for thing := range has {
				thing.end()
			}
		}()
	}
}

// own has end run once owner id is over, unless release is called before.
// False, with end run at once, when it is over already.
func own(id uint64, end func()) (release func(), ok bool) {
	if v, _ := owners.all.Load(id); v != nil {
		if o, thing := v.(*owner), (&owned{end: end}); o.add(thing) {
			return func() { o.release(thing) }, true
		}
	}
	end()
	return func() {}, false
}

func (o *owner) add(thing *owned) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.over {
		return false
	}
	o.has[thing] = struct{}{}
	return true
}

func (o *owner) release(thing *owned) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.over { // its things are being ended otherwise
		delete(o.has, thing)
	}
}

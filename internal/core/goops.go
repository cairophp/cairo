package core

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"unsafe"

	"github.com/cairophp/cairo/internal/wire"
)

// GoOp is a Go operation that PHP APIs call through
// Cairo\Internal\Go::call(). Inside a request fiber it runs in a goroutine
// of its own with the request's context while the fiber is suspended;
// elsewhere (the declare phase, offload threads) the PHP thread waits for it
// with a background context. The payload is the array PHP passed, in
// internal/wire's form: wire.Unmarshal reads it as encoding/json would its
// JSON. The result goes back to PHP the same way. An error is raised in PHP
// as a RuntimeException, so operations report expected failures inside
// their result instead.
type GoOp func(ctx context.Context, payload []byte) (any, error)

// handler is what the name of an operation stands for: a GoOp, a FiberOp,
// or neither for a name that nothing registered.
type handler struct {
	name  string
	plain GoOp
	fiber FiberOp
	keeps bool // plain's result is its fiber's although its context has ended (RegisterTakingOp)
}

// ops has every operation under its name, of both kinds: a call from a
// fiber asked one table and then the other, and each asks for a hash of
// the name.
var ops = map[string]*handler{}

// RegisterOp adds an operation; call it from init().
func RegisterOp(name string, fn GoOp) {
	ops[name] = &handler{name: name, plain: fn}
}

// RegisterTakingOp adds an operation that takes something which nobody can
// put back (a message off a stream, a value off a channel) or makes
// something that somebody has to close (a connection). Its context can end
// in the moment that it succeeds: what another operation returned then is
// dropped, and the fiber is told of the end of its context alone, while the
// result of this one still reaches the fiber, whose next wait learns of the
// end. One that took nothing by then returns an error, as any other.
func RegisterTakingOp(name string, fn GoOp) {
	ops[name] = &handler{name: name, plain: fn, keeps: true}
}

// FiberOp is an operation that only a fiber can ask for: what PHP's hooked
// functions (connect, TLS, DNS) do in a goroutine while the fiber
// is suspended. It returns what the fiber wakes up with: a result,
// or the text of an error. Unlike a GoOp it decides itself what the end of
// the context means, because a socket that did connect must still reach PHP,
// which owns it from then on.
type FiberOp func(ctx context.Context, payload []byte) (result any, errText string)

// RegisterFiberOp adds a fiber operation; call it from init().
func RegisterFiberOp(name string, fn FiberOp) {
	ops[name] = &handler{name: name, fiber: fn}
}

// named is the operation that the n bytes at name spell. The table is asked
// with PHP's own bytes, which a lookup does not keep, so a call makes no
// copy of the name: the operation has it. Only a name that nothing
// registered is copied, for the error that says so.
func named(name *C.char, n C.int) *handler {
	if h := ops[unsafe.String((*byte)(unsafe.Pointer(name)), int(n))]; h != nil {
		return h
	}
	return &handler{name: C.GoStringN(name, n)}
}

// goCall runs an operation on the calling PHP thread. Its answer is a map
// with "result" or "error" in internal/wire's form, n bytes: written into
// buf, which is the caller's and has room for size bytes, and then nil is
// returned; or, when it is longer, C memory that the caller frees. Most
// answers are a few bytes, and C memory of their own was a call into C for
// each. The arguments are copied: a handler may keep what it read of them (a
// wire.Raw is a slice of the payload), and PHP frees them after the call.
//
//export goCall
func goCall(name *C.char, nn C.int, data *C.char, dn C.int, buf *C.char, size C.int, n *C.int) unsafe.Pointer {
	own := (*byte)(unsafe.Pointer(buf))
	b := wire.AppendMap(unsafe.Slice(own, int(size))[:0], 1)
	if res, errText := callOp(named(name, nn), C.GoBytes(unsafe.Pointer(data), dn)); errText != "" {
		b = wire.AppendString(wire.AppendKey(b, "error"), errText)
	} else {
		b = wire.AppendValue(wire.AppendKey(b, "result"), res)
	}
	*n = C.int(len(b))
	if unsafe.SliceData(b) == own {
		return nil // it fit: append() never left the caller's buffer
	}
	return C.CBytes(b)
}

// callOp runs operation h for goCall: its result, or the text of its error.
func callOp(h *handler, payload []byte) (res any, errText string) {
	defer func() {
		if r := recover(); r != nil {
			res, errText = nil, panicked(Logger(), h.name, r)
		}
	}()
	if h.plain == nil {
		return nil, "unknown operation " + h.name
	}
	res, err := h.plain(context.Background(), payload)
	if err != nil {
		return nil, err.Error()
	}
	return res, ""
}

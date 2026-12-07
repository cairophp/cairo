package sapi

/*
#include "native_rust.h"
*/
import "C"

import (
	"context"
	"errors"
	"unsafe"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/funcs"
)

// The other direction for a library in Rust: its functions call the PHP
// handlers that server.php declared (cairo::call), as Go's do with
// cairo.Call, and it has functions that the server starts (`start` in
// cairo::module!), as Go has cairo.OnStart. Both go through
// internal/funcs, so Rust reaches what Go reaches and nothing else.

// rustStarted has the context of each function that the server started,
// by its number among them.
var rustStarted []context.Context

// rustStart has the server run function i of the library, which is none
// of PHP's, once it has started. It keeps a thread of Go's until it
// returns, and takes no place among the calls that wait.
func rustStart(i int, name string) {
	number := len(rustStarted)
	rustStarted = append(rustStarted, nil)
	funcs.OnStart(func(ctx context.Context) error {
		rustStarted[number] = ctx
		if _, failed := rustUnder(ctx, i, -int64(number)-1, nil, nil); failed != nil {
			return errors.New("the Rust function " + name + ": " + failed.Kind + ": " + failed.Message)
		}
		return nil
	})
}

// inRust marks the context of a handler that a Rust function called from
// one of the places: a Rust function that waits is refused under it
// (rustWait).
type inRust struct{}

// rustContext is the context for what the call that C names by number
// asks of Go: a place among the calls that wait, counted from 1, or a
// function that the server started, counted down from -1. A call asks on
// its own thread and while it runs, so what it reads is its own.
func rustContext(number int64) context.Context {
	switch held := rustWaits().held; {
	case number > 0 && number <= int64(len(held)) && held[number-1] != nil:
		return context.WithValue(held[number-1], inRust{}, true)
	case number < 0 && -number <= int64(len(rustStarted)):
		return rustStarted[-number-1]
	}
	return nil
}

// goRustCall is cairo::call: one call of a PHP handler from a function of
// the library, under the context of the function's own call. C checked
// the lengths, and take has the answer before this returns: the result,
// or the failure as its kind, a zero byte and its message.
//
//export goRustCall
func goRustCall(number C.int64_t, name *C.char, nameLen C.size_t, args *C.char, argsLen C.size_t, take C.cairo_rust_take, into unsafe.Pointer) {
	res, failed := rustCallPHP(rustContext(int64(number)), C.GoStringN(name, C.int(nameLen)), C.GoBytes(unsafe.Pointer(args), C.int(argsLen)))
	failure := C.int(0)
	if failed != nil {
		failure, res = 1, append(append([]byte(failed.Kind), 0), failed.Message...)
	}
	C.cairo_rust_taken(take, into, failure, (*C.char)(unsafe.Pointer(unsafe.SliceData(res))), C.size_t(len(res)))
}

// rustCallPHP calls the handler. A call that its context ended fails as
// the context did, whichever side saw the end first, as cairo.Call has it.
func rustCallPHP(ctx context.Context, name string, args []byte) ([]byte, *funcs.Failure) {
	if ctx == nil {
		// A quick function has no context to call under, and the crate
		// gives it none: this is no call of the crate's.
		return nil, &funcs.Failure{Kind: funcs.Reentrant, Message: "only a function that waits or that the server started can call the handler " + name}
	}
	res, failed := funcs.CallHandler(ctx, name, args)
	if failed != nil && ctx.Err() != nil {
		return nil, &funcs.Failure{Kind: core.CtxError(ctx), Message: ctx.Err().Error()}
	}
	return res, failed
}

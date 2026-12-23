package sapi

/*
#include "native_quick.h"
*/
import "C"

import (
	"context"
	"math"
	"unsafe"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/funcs"
)

// The way of a quick native function, which runs on the PHP thread that
// calls it. Through an operation such a call was 740 ns for a function of
// four floats, and is 290 on this way (cairophp/benchmarks,
// IMPROVEMENTS.md, step 36): Cairo\Native::call() is C (native_quick.c),
// which knows each function by a number, and what crosses is that number,
// the arguments where the thread packed them, and room on the thread's
// stack for the result. No name is hashed, nothing is copied on the way
// in, and the result is in no envelope.

func init() {
	registerC(&C.cairo_native_quick)
}

// quick has the functions that run on the calling thread, by their
// numbers. RegisterFuncs fills it before the engine starts, and nothing
// writes it afterwards.
var quick []funcs.Func

// goNativeName writes the name of quick function i into buf, which has
// room for any name, and returns its length: -1 past the last one. C asks
// once, at module startup. A name longer than the room is a broken check
// of names (ValidName), and C would take it for the end of the functions:
// that stops the binary instead.
//
//export goNativeName
func goNativeName(i C.int, buf *C.char, size C.int) C.int {
	if int(i) >= len(quick) {
		return -1
	}
	if len(quick[i].Name) > int(size) {
		panic("cairo: the native function " + quick[i].Name + " has a name longer than C has room for")
	}
	return C.int(copy(unsafe.Slice((*byte)(unsafe.Pointer(buf)), int(size)), quick[i].Name))
}

// goNativeQuick runs quick function id on the calling PHP thread. The
// answer is written into the call's room, and nil returned, or when it is
// longer comes in C memory that the caller frees. The function reads its
// arguments in the thread's own memory, which is why a funcs.Call keeps
// nothing of them.
//
//export goNativeQuick
func goNativeQuick(id C.int, call *C.cairo_native_call) unsafe.Pointer {
	room := unsafe.Slice((*byte)(unsafe.Pointer(call.room)), int(call.size))
	res, failed := runQuick(int(id), unsafe.Slice((*byte)(unsafe.Pointer(call.args)), int(call.args_len)), room[:0])
	if failed == nil && len(res) > math.MaxInt32 {
		failed = &funcs.Failure{Kind: funcs.Internal, Message: "the result is larger than 2 GB"}
	}
	if failed != nil {
		call.failed = 1
		res = append(append(append(room[:0], failed.Kind...), 0), failed.Message...)
	}
	call.len = C.int(len(res))
	if len(res) == 0 || unsafe.SliceData(res) == unsafe.SliceData(room) {
		return nil // it fit: append() never left the caller's room
	}
	return C.CBytes(res)
}

// runQuick is one call of quick function id. A function that panics fails
// its own call, as an operation does: PHP gets `internal`, the log the
// panic and its stack, and the process goes on.
func runQuick(id int, args, out []byte) (res []byte, failed *funcs.Failure) {
	if uint(id) >= uint(len(quick)) {
		return nil, &funcs.Failure{Kind: funcs.Unknown, Message: "this binary has no native function of that number"}
	}
	f := &quick[id]
	defer func() {
		if r := recover(); r != nil {
			res, failed = nil, &funcs.Failure{Kind: funcs.Internal, Message: core.Panicked(nativeOp+f.Name, r)}
		}
	}()
	return f.Call(context.Background(), args, out)
}

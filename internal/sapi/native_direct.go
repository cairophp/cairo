package sapi

/*
#include <stdint.h>
#include <stdlib.h>
#include "native_direct.h"
#include "native_quick.h"
*/
import "C"

import (
	"math"
	"unsafe"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/funcs"
)

// A native function is a PHP function of its own too: geo.distance is
// Native\Geo\distance(from: $a, to: $b). C makes the functions when the
// module starts (native_direct.c), from what Go says of each here, and
// that is the whole list: PHP code can define none under a name that is
// taken, and no request adds one. A quick function whose parameters and
// result are numbers alone is called with eight bytes for each and nothing
// packed (goNativeScalars); any other quick one gets its arguments packed
// from PHP's values under the parameters' names, with no PHP array in
// between; one that a fiber waits for goes on to Cairo\Native in PHP.

func init() {
	registerC(&C.cairo_native_direct)
}

// directFn is a function with its number among the quick ones, -1 for one
// that a fiber waits for.
type directFn struct {
	funcs.Func
	quick int
}

// direct has every function. RegisterFuncs fills it before the engine
// starts, and nothing writes it afterwards.
var direct []directFn

// How C calls a function (native_direct.c).
const (
	callScalars = 1
	callArray   = 2
	kindNull    = 0x80
)

// args is the one parameter of a function that takes the array as
// Cairo\Native::call() does.
var args = []funcs.Param{{Name: "args", Kind: funcs.Array, Optional: true}}

// scalar is whether a value of kind k crosses as eight bytes.
func scalar(k funcs.Kind, null bool) bool {
	return !null && (k == funcs.Bool || k == funcs.Int || k == funcs.Float)
}

// describe writes what C needs to make f's PHP function: how it is called
// and what it returns, its number, its two names, and each parameter's
// kind and name. Every string is behind its length in one byte.
func (f *directFn) describe() []byte {
	params, call := f.Params, byte(0)
	if params == nil || len(params) > funcs.MaxParams {
		params, call = args, callArray
	} else if f.quick >= 0 && f.Scalars != nil && len(params) <= funcs.MaxSlots && scalar(f.Result, f.ResultNull) {
		call = callScalars
		for _, p := range params {
			if !scalar(p.Kind, p.Null) {
				call = 0
			}
		}
	}
	required := 0
	for required < len(params) && !params[required].Optional {
		required++
	}
	result := byte(f.Result)
	if f.ResultNull {
		result |= kindNull
	}
	b := []byte{call, result, byte(len(params)), byte(required), byte(f.quick), byte(f.quick >> 8), byte(f.quick >> 16), byte(f.quick >> 24)}
	text := func(s string) { b = append(append(b, byte(len(s))), s...) }
	text(funcs.PHPName(f.Name))
	text(f.Name)
	for _, p := range params {
		kind := byte(p.Kind)
		if p.Null {
			kind |= kindNull
		}
		b = append(b, kind)
		text(p.Name)
	}
	return b
}

// goNativeDirect writes the description of function i into buf and
// returns its length: -1 past the last one. C asks once, at module
// startup, with room for the longest.
//
//export goNativeDirect
func goNativeDirect(i C.int, buf *C.char, size C.int) C.int {
	if int(i) >= len(direct) {
		return -1
	}
	b := direct[i].describe()
	if len(b) > int(size) {
		panic("cairo: the description of native function " + direct[i].Name + " is longer than C has room for")
	}
	return C.int(copy(unsafe.Slice((*byte)(unsafe.Pointer(buf)), int(size)), b))
}

// goNativeScalars runs quick function id with numbers alone: n values of
// eight bytes each in, one out. A failure is written into the call's
// room, or when it is longer comes in C memory that the caller frees.
//
//export goNativeScalars
func goNativeScalars(id C.int, slots *C.uint64_t, n C.int, call *C.cairo_native_call) C.uint64_t {
	res, failed := runScalars(int(id), unsafe.Slice((*uint64)(unsafe.Pointer(slots)), int(n)))
	if failed == nil {
		return C.uint64_t(res)
	}
	room := unsafe.Slice((*byte)(unsafe.Pointer(call.room)), int(call.size))
	text := append(append(append(room[:0], failed.Kind...), 0), failed.Message...)
	if len(text) > math.MaxInt32 {
		text = text[:math.MaxInt32]
	}
	call.len = C.int(len(text))
	call.failed = 1
	if unsafe.SliceData(text) != unsafe.SliceData(room) {
		call.far = (*C.char)(C.CBytes(text)) // it did not fit: append() left the caller's room
	}
	return 0
}

// runScalars is one such call. A function that panics fails its own call,
// as in runQuick.
func runScalars(id int, slots []uint64) (res uint64, failed *funcs.Failure) {
	if uint(id) >= uint(len(quick)) || quick[id].Scalars == nil {
		return 0, &funcs.Failure{Kind: funcs.Unknown, Message: "this binary has no native function of that number"}
	}
	f := &quick[id]
	defer func() {
		if r := recover(); r != nil {
			res, failed = 0, &funcs.Failure{Kind: funcs.Internal, Message: core.Panicked(nativeOp+f.Name, r)}
		}
	}()
	return f.Scalars(slots)
}

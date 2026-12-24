package sapi

/*
#include <stdlib.h>
#include "native_rust.h"
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/wire"
)

// Native functions written in Rust: a library built on the crate in
// rust/cairo and linked into the binary. Its functions join the registry
// as Go's do (internal/funcs: a name, a kind, a call on bytes), so PHP
// calls them the same way and `cairo funcs` lists them. A quick one is
// called from C on the PHP thread, with no Go on the way
// (native_rust.c); one that waits runs on a thread of Go's while its
// fiber is suspended, and that thread is the function's for its length,
// which is why such calls are bounded.

// rust has a function's number among the library's by its name.
var rust = map[string]int{}

// RustModule takes the functions of the Rust library that is linked into
// the binary: init is its one symbol, cairo_rust_init. Call it while
// package main initializes its variables, which is before its init()
// calls RegisterFuncs. A library that does not fit this binary is a
// mistake in the build, and panics.
func RustModule(init unsafe.Pointer) {
	var refused C.int
	abi := C.cairo_rust_load((C.cairo_rust_init_fn)(init), C.uint32_t(wire.Version), &refused)
	switch {
	case abi != C.CAIRO_RUST_ABI:
		panic(fmt.Sprintf("cairo: the Rust library was built with the cairo crate of boundary %d and this binary has %d: build both from one release of Cairo", abi, C.CAIRO_RUST_ABI))
	case refused > 0:
		panic(fmt.Sprintf("cairo: the Rust library registered %d functions that Cairo cannot take", refused))
	}
	for i := 0; i < int(C.cairo_rust_count()); i++ {
		r := C.cairo_rust_at(C.int(i))
		switch name := C.GoStringN(r.name, C.int(r.name_len)); {
		case r.flags&C.CAIRO_RUST_START != 0:
			rustStart(i, name)
			continue
		case r.flags&C.CAIRO_RUST_ROUTE != 0:
			funcs.RegisterRoute(funcs.Route{Name: name, Lang: funcs.Rust, Handler: rustRoute(i, name), WholeBody: true})
			continue
		}
		f := rustFunc(i)
		funcs.Register(f)
		rust[f.Name] = i
	}
}

// rustFunc is function i of the library as the registry has it.
func rustFunc(i int) funcs.Func {
	r := C.cairo_rust_at(C.int(i))
	text := func(at *C.char, n C.size_t) string { return C.GoStringN(at, C.int(n)) }
	f := funcs.Func{
		Name:  text(r.name, r.name_len),
		Quick: r.flags&C.CAIRO_RUST_QUICK != 0,
		In:    text(r.input, r.input_len),
		Out:   text(r.output, r.output_len),
	}
	var ok bool
	if f.Params, f.Result, f.ResultNull, ok = rustParams(C.GoBytes(unsafe.Pointer(r.params), C.int(r.params_len))); !ok {
		panic("cairo: the Rust library describes function " + f.Name + " in a form this binary cannot read")
	}
	if f.Quick {
		f.Call = func(_ context.Context, args, out []byte) ([]byte, *funcs.Failure) {
			return rustRun(i, rustIn{args: args}, out)
		}
		if r.scalars != nil {
			f.Scalars = func(slots []uint64) (uint64, *funcs.Failure) { return rustScalars(i, slots) }
		}
		return f
	}
	f.Call = func(ctx context.Context, args, out []byte) ([]byte, *funcs.Failure) {
		return rustWait(ctx, i, args, out)
	}
	return f
}

// How the crate describes a function's PHP function (describe.rs).
const (
	rustNull     = 0x80
	rustOptional = 0x40
	rustArray    = 0xff // no parameters of its own: it takes the one array
)

// rustParams reads that description: the result's kind, the number of
// parameters, and each parameter's kind and name. A function with a
// parameter that PHP cannot name, or with too many, takes the array, as
// one of Go's does.
func rustParams(b []byte) (params []funcs.Param, result funcs.Kind, null, ok bool) {
	if len(b) < 2 {
		return nil, 0, false, false
	}
	result, null = funcs.Kind(b[0]&^rustNull), b[0]&rustNull != 0
	n, b := int(b[1]), b[2:]
	if n == rustArray {
		return nil, result, null, len(b) == 0
	}
	params, named := make([]funcs.Param, 0, n), true
	for ; n > 0; n-- {
		if len(b) < 2 || len(b) < 2+int(b[1]) {
			return nil, 0, false, false
		}
		p := funcs.Param{
			Name:     string(b[2 : 2+int(b[1])]),
			Kind:     funcs.Kind(b[0] &^ (rustNull | rustOptional)),
			Null:     b[0]&rustNull != 0,
			Optional: b[0]&rustOptional != 0,
		}
		named = named && funcs.ValidParam(p.Name)
		params, b = append(params, p), b[2+len(p.Name):]
	}
	if !named || len(params) > funcs.MaxParams {
		params = nil
	}
	return params, result, null, len(b) == 0
}

// goNativeRust is the number among the Rust functions of quick function
// id, or -1 for one of Go's. C asks once, at module startup, and calls
// those itself from then on.
//
//export goNativeRust
func goNativeRust(id C.int) C.int {
	if int(id) < len(quick) {
		if i, is := rust[quick[id].Name]; is {
			return C.int(i)
		}
	}
	return -1
}

// rustRoom is the room that a call made from Go gives the answer: a
// longer one comes in C memory.
const rustRoom = 1024

// rustRooms has those rooms. A call copies its answer out of its room,
// and nothing but an answer's own bytes is read from one, so a room goes
// back as it is. A room made for each call was a kilobyte of garbage a
// call: 1.75 µs for a call that returns at once against 1.3 with these.
var rustRooms = sync.Pool{New: func() any { return new([rustRoom]byte) }}

// rustIn is what a call made from Go hands the function besides room.
type rustIn struct {
	args     []byte
	scalars  bool
	deadline int64  // when the context ends, in nanoseconds since 1970: 0 for never
	done     *int32 // set once the context has ended
	ctx      int64  // the context's number (rustContext), 0 for a call with none
}

// rustRun is one call of function i from Go: the result appended to out,
// or the failure.
func rustRun(i int, in rustIn, out []byte) ([]byte, *funcs.Failure) {
	room := rustRooms.Get().(*[rustRoom]byte)
	defer rustRooms.Put(room)
	call := C.cairo_rust_in{
		args:        (*C.char)(unsafe.Pointer(unsafe.SliceData(in.args))),
		args_len:    C.size_t(len(in.args)),
		room:        (*C.char)(unsafe.Pointer(room)),
		size:        rustRoom,
		deadline_ns: C.int64_t(in.deadline),
		done:        (*C.int32_t)(unsafe.Pointer(in.done)),
		ctx:         C.int64_t(in.ctx),
	}
	if in.scalars {
		call.scalars = 1
	}
	res := C.cairo_rust_call(C.int(i), call)
	answer := room[:min(int(res.len), rustRoom)]
	if res.far != nil {
		answer = C.GoBytes(unsafe.Pointer(res.far), C.int(res.len))
		C.free(unsafe.Pointer(res.far))
	}
	if res.failed != 0 {
		kind, message, _ := bytes.Cut(answer, []byte{0})
		return nil, &funcs.Failure{Kind: string(kind), Message: string(message)}
	}
	if res.far != nil && len(out) == 0 {
		return answer, nil
	}
	return append(out, answer...), nil
}

// rustScalars is the call with numbers alone from Go, which PHP's own
// calls never take: C makes those itself.
func rustScalars(i int, slots []uint64) (uint64, *funcs.Failure) {
	args := unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(slots))), 8*len(slots))
	res, failed := rustRun(i, rustIn{args: args, scalars: true}, nil)
	if failed != nil {
		return 0, failed
	}
	return binary.NativeEndian.Uint64(res), nil
}

// rustPlaces has a place for each call of a Rust function that may wait.
// Such a call holds a thread for its length, where a goroutine of Go's
// function holds a few kilobytes, so they are bounded: 64 at a time, or
// what CAIRO_NATIVE_WAITS says (1 to 4096). A call beyond that waits for
// a place, under its context.
type rustPlaces struct {
	free chan int
	// held has the context of the call in each place, for what the
	// function asks Go under it (rustContext). A place is its call's
	// alone: nobody else reads or writes its context meanwhile.
	held []context.Context
}

var rustWaits = sync.OnceValue(func() *rustPlaces {
	n := 64
	if set, err := strconv.Atoi(os.Getenv("CAIRO_NATIVE_WAITS")); err == nil && set >= 1 && set <= 4096 {
		n = set
	}
	p := &rustPlaces{free: make(chan int, n), held: make([]context.Context, n)}
	for place := range n {
		p.free <- place
	}
	return p
})

// rustWait is one call of a function that may wait, on this goroutine's
// thread. The function is told when ctx ends and is not interrupted: PHP
// has the context's exception by then, and the place is the call's until
// the function returns.
func rustWait(ctx context.Context, i int, args, out []byte) ([]byte, *funcs.Failure) {
	if ctx.Value(inRust{}) != nil {
		// With every place held by a call that waits for such a call, none
		// would ever be free again.
		return nil, &funcs.Failure{Kind: funcs.Reentrant, Message: "a Rust function that waits was called from a handler that a Rust function that waits is waiting for: the first holds a place that this one would wait for"}
	}
	place, failed := rustPlace(ctx)
	if failed != nil {
		return nil, failed
	}
	defer rustLeave(place)
	return rustUnder(ctx, i, int64(place)+1, args, out)
}

// rustPlace waits under ctx for one of the places, which rustLeave gives
// back.
func rustPlace(ctx context.Context) (int, *funcs.Failure) {
	places := rustWaits()
	select {
	case place := <-places.free:
		places.held[place] = ctx
		return place, nil
	case <-ctx.Done():
		return 0, &funcs.Failure{Kind: funcs.Failed, Message: "the call ended before a thread was free for it"}
	}
}

func rustLeave(place int) {
	places := rustWaits()
	places.held[place] = nil
	places.free <- place
}

// rustUnder is one call of function i that is told of ctx: its deadline,
// its end, and its number for what the function asks Go under it.
func rustUnder(ctx context.Context, i int, number int64, args, out []byte) ([]byte, *funcs.Failure) {
	in := rustIn{args: args, done: new(int32), ctx: number}
	if at, has := ctx.Deadline(); has {
		// 0 is no deadline, which one that nanoseconds cannot tell is too.
		if ns, told := wire.UnixNano(at); told {
			in.deadline = max(ns, 1)
		}
	}
	stop := context.AfterFunc(ctx, func() { atomic.StoreInt32(in.done, 1) })
	defer stop()
	return rustRun(i, in, out)
}

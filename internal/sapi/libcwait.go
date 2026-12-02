package sapi

/*
#include "nonblock_libc.h"
*/
import "C"

import (
	"context"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// The calls of libc's that wait inside libc (nonblock_libc.c): a fiber
// registers one, parks, and its operation has a goroutine make the call.

var (
	libcCalls sync.Map     // id => the call's memory in C, until its operation takes it
	libcIDs   atomic.Int32 // the last id given out
	// Each call holds a system thread while libc waits: no more than these
	// at a time, and the others wait in Go.
	libcSlots = make(chan struct{}, 32)
)

//export goLibcBegin
func goLibcBegin(call unsafe.Pointer) C.int {
	id := libcIDs.Add(1) & 0x7fffffff
	libcCalls.Store(id, call)
	return C.int(id)
}

// goLibcDrop forgets a call that no operation took, and says whether there
// was one: its fiber could not wait, and makes the call itself.
//
//export goLibcDrop
func goLibcDrop(id C.int) C.int {
	if _, registered := libcCalls.LoadAndDelete(int32(id)); registered {
		return 1
	}
	return 0
}

// libcCall has a goroutine make registered call id and returns when it is
// done, or when ctx ends: libc's call cannot be ended, so it goes on alone
// (cairo_libc_call() frees the memory of a call whose fiber has left). A
// call that still waits for its turn then is never made: what waits there
// is no more than the fibers that wait for it.
func libcCall(ctx context.Context, id int) error {
	call, ok := libcCalls.LoadAndDelete(int32(id))
	if !ok {
		return syscall.EINVAL
	}
	made := make(chan struct{})
	go func() {
		if !libcTurn(ctx) {
			C.cairo_libc_unmade(call.(unsafe.Pointer))
			return
		}
		C.cairo_libc_call(call.(unsafe.Pointer))
		<-libcSlots
		close(made)
	}()
	select {
	case <-made:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// libcTurn waits for one of libcSlots and says whether it has one: not when
// ctx ended first.
func libcTurn(ctx context.Context) bool {
	select {
	case libcSlots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

package core

/*
#include <stdlib.h>
*/
import "C"

import "unsafe"

// goShared does one step on what the threads share by a name, for the PHP
// thread that calls it (cairo_shared() in shared_call.c): on map id, or on
// channel id for a step of a channel's. The key and the two values are
// internal/wire's bytes of PHP's, and so is the answer, n bytes: written
// into buf, which is the caller's and has room for size bytes, and then nil
// is returned; or, when it is longer, C memory that the caller frees.
//
//export goShared
func goShared(what, id C.int, key *C.char, kn C.int, a *C.char, an C.int, b *C.char, bn C.int,
	buf *C.char, size C.int, n, status *C.int) unsafe.Pointer {
	own := (*byte)(unsafe.Pointer(buf))
	out, ended := sharedStep(unsafe.Slice(own, int(size))[:0], int(what), int(id),
		unsafe.String((*byte)(unsafe.Pointer(key)), int(kn)), view(a, an), view(b, bn))
	*n, *status = C.int(len(out)), C.int(ended)
	if len(out) == 0 || unsafe.SliceData(out) == own {
		return nil // it fit: append() never left the caller's buffer
	}
	return C.CBytes(out)
}

// view is n bytes of C's as a slice, for the length of the call.
func view(p *C.char, n C.int) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(p)), int(n))
}

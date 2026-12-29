package core

/*
#include <stdlib.h>
#include <string.h>
#include "lend.h"
*/
import "C"

import (
	"context"
	"unsafe"

	"github.com/cairophp/cairo/internal/wire"
)

// pinMin is the size from which a request's body is not copied for its
// event: it stays where the server read it, pinned, and the PHP thread makes
// its string from there. Go's memory is only read by C between the event's
// queueing and the call's end, which is when the request is given back
// (request.free): the thread has answered, or it has ended and its inbox was
// drained, or the event was never queued. Not in classic mode, where PHP
// reads the body out of the event for as long as the script runs, and after
// its answer (cserve.c).
const pinMin = 16 << 10

// DispatchLent is Dispatch for a caller that only passes the body on, as a
// server does that writes it to its client. A large body is then lent and
// not copied: where lent is not nil, body is memory of C's or of PHP's, as
// wire.Lent has it.
func (e *Engine) DispatchLent(ctx context.Context, ev wire.Event) (meta, body []byte, lent wire.Lent, err error) {
	a, err := e.dispatch(ctx, ev)
	if err != nil {
		return nil, nil, nil, err
	}
	if a.mem == nil {
		return a.meta, a.body, nil, nil
	}
	return a.meta, a.body, &lentBody{a}, nil
}

// free gives back the body that the reply was lent, if any. Nothing may read
// the body afterwards.
func (a *reply) free() {
	switch {
	case a.mem == nil:
	case a.phps:
		C.cairo_lend_back((*C.cairo_msg)(a.mem))
	default:
		C.free(a.mem)
	}
	a.mem, a.body = nil, nil
}

// lentBody is the body of an answer that its caller has not given back yet.
type lentBody struct{ reply }

func (l *lentBody) Release() { l.free() }

// Keep copies what is left of PHP's string into memory of C's, as the body
// of an answer that PHP does not lend is: a copy of Go's would be garbage
// for its collector (lendMin).
func (l *lentBody) Keep(from int) []byte {
	rest := l.body[from:]
	if !l.phps {
		return rest
	}
	mem := C.malloc(C.size_t(max(len(rest), 1))) // never nil: cgo ends the process instead
	C.memcpy(mem, unsafe.Pointer(unsafe.SliceData(rest)), C.size_t(len(rest)))
	n := len(rest)
	l.free()
	l.mem, l.phps, l.body = mem, false, unsafe.Slice((*byte)(mem), n)
	return l.body
}

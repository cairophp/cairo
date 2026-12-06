package core

/*
#include "extension.h"
*/
import "C"

import "unsafe"

// RegisterC adds the C side of an extension to the SAPI module: what to run
// at module startup and when a PHP request of a thread ends, and the PHP functions it
// brings. Call it from init() with the address of the cairo_extension the
// extension's header declares. It crosses as an unsafe.Pointer because cgo
// gives every package its own C types.
func RegisterC(ext unsafe.Pointer) {
	if C.cairo_extension_add((*C.cairo_extension)(ext)) != 0 {
		panic("core: too many C extensions, raise CAIRO_MAX_EXTENSIONS")
	}
}

// OnPHPThread is whether the caller runs on a PHP thread: inside a call
// that PHP made on its own thread (Go::callNow), which that thread waits
// for. What needs a PHP thread to answer must not wait there: the thread
// that would answer may be this one. A goroutine of Go's own runs on no
// PHP thread.
func OnPHPThread() bool { return C.cairo_thread_id() >= 0 }

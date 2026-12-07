//go:build rustfuncs

package main

/*
#cgo LDFLAGS: -L${SRCDIR}/../../test/testdata/rustfuncs/target/release -lcairo_test_rustfuncs -lgcc_s -lm -ldl
#include <stdint.h>

// The one symbol of a library built on the crate in rust/cairo.
uint32_t cairo_rust_init(const void *host);
*/
import "C"

import (
	"unsafe"

	"github.com/cairophp/cairo/internal/sapi"
)

// The Rust functions of examples/native-rust and of the end-to-end tests
// (test/testdata/rustfuncs, built with cargo before this): the binary
// that the tests build where CAIRO_TEST_RUST asks for it has them, and no
// other. A package's variables are set before its init() runs, so the
// functions are registered when funcs.go hands them on.
var _ = rustModule()

func rustModule() bool {
	sapi.RustModule(unsafe.Pointer(C.cairo_rust_init))
	return true
}

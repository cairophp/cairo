//go:build rust

package main

/*
#cgo LDFLAGS: -lcairo_rust -lm -ldl
#include <stdint.h>

// The one symbol of a library built on the crate in rust/cairo.
uint32_t cairo_rust_init(const void *host);
*/
import "C"

import (
	"unsafe"

	"github.com/cairophp/cairo/internal/sapi"
)

// The Rust functions of a build that has some: an app's library, which
// the builder builds (cairo-build --with-rust), or the one of the
// end-to-end tests (CAIRO_TEST_RUST). scripts/rust-lib.sh writes it as
// libcairo_rust.a, and whoever builds names its directory to the linker
// (CGO_LDFLAGS). A package's variables are set before its init() runs, so
// the functions are registered when funcs.go hands them on.
var _ = rustModule()

func rustModule() bool {
	sapi.RustModule(unsafe.Pointer(C.cairo_rust_init))
	return true
}

//go:build examplefuncs

package main

// The native functions of examples/native and of the end-to-end tests: the
// binary that the tests build has them, and no other.
import (
	_ "github.com/cairophp/cairo/examples/native/geo"
	_ "github.com/cairophp/cairo/test/probe"
)

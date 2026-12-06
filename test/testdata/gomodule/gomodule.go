// Package gomodule is a Go module outside Cairo's own, as an app's is. CI
// builds it into a binary with the builder (scripts/cairo-build --with this
// directory) and runs the suite against that binary: it registers a function
// of its own and brings the functions that test/native_test.go calls.
package gomodule

import (
	"github.com/cairophp/cairo"
	_ "github.com/cairophp/cairo/examples/native/geo"
	_ "github.com/cairophp/cairo/test/probe"
)

type who struct {
	Name string `json:"name"`
}

func init() {
	cairo.QuickFunc("module.hello", func(in who) (string, error) {
		return "hello " + in.Name, nil
	})
}

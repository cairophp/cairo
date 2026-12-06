package main

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/sapi"
)

// The native functions of this binary become operations here: Go runs the
// init() of package main after that of every package it imports, so each
// package that registers functions has done so.
func init() { sapi.RegisterFuncs() }

// listFuncs prints the native functions that PHP code can call in this
// binary: the name, where it runs and its types.
func listFuncs() error {
	all := funcs.All()
	if len(all) == 0 {
		fmt.Println("this binary has no native functions")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, f := range all {
		kind := "waits"
		if f.Quick {
			kind = "quick"
		}
		fmt.Fprintf(w, "%s\t%s\t%s -> %s\n", f.Name, kind, f.In, f.Out)
	}
	return w.Flush()
}

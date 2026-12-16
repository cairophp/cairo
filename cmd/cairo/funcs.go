package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"text/tabwriter"

	"github.com/cairophp/cairo/internal/codegen"
	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/sapi"
)

// The native functions of this binary become operations here: Go runs the
// init() of package main after that of every package it imports, so each
// package that registers functions has done so.
func init() { sapi.RegisterFuncs() }

// listFuncs prints the native functions that PHP code can call in this
// binary: the name, where it runs, its types and the PHP function it is;
// then the native routes, by name and language (the class that declares
// one). With --stubs DIR it writes those PHP functions as stubs instead, a
// file for each namespace (DIR/Native/Geo/functions.php).
func listFuncs(args []string) error {
	fs := flag.NewFlagSet("funcs", flag.ContinueOnError)
	stubs := fs.String("stubs", "", "write PHP stubs of the functions into this directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("cairo funcs takes no argument: %q", fs.Arg(0))
	}
	all, routes := funcs.All(), funcs.Routes()
	if *stubs != "" && len(all) > 0 {
		return writeStubs(*stubs, all)
	}
	if len(all)+len(routes) == 0 || *stubs != "" {
		fmt.Println("this binary has no native functions")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, f := range all {
		kind := "waits"
		if f.Quick {
			kind = "quick"
		}
		fmt.Fprintf(w, "%s\t%s\t%s -> %s\t%s\n", f.Name, kind, f.In, f.Out, funcs.Signature(f))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	// The routes in a table of their own, so that adding one does not move
	// the columns of the functions.
	if len(all) > 0 && len(routes) > 0 {
		fmt.Println()
	}
	for _, r := range routes {
		class := "GoRoute"
		if r.Lang == funcs.Rust {
			class = "RustRoute"
		}
		fmt.Fprintf(w, "%s\t%s route\tnew Cairo\\Http\\%s('%s')\n", r.Name, r.Lang, class, r.Name)
	}
	return w.Flush()
}

// writeStubs writes the stubs of all under dir, through a root of it.
func writeStubs(dir string, all []funcs.Func) error {
	var files []codegen.File
	for path, content := range funcs.Stubs(all) {
		files = append(files, codegen.File{Path: path, Content: content})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	if err := codegen.Write(dir, files); err != nil {
		return err
	}
	for _, f := range files {
		fmt.Println(filepath.Join(dir, filepath.FromSlash(f.Path)))
	}
	return nil
}

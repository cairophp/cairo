package main

import (
	"flag"
	"fmt"
	"slices"
)

// oneArgument reads the flags of a command that takes one argument at most
// (serve's server file, admin's request), which may stand before, between
// or after the flags, and returns it. Go's flag set stops at the first
// argument that is no flag, and what stood behind it was dropped without a
// word: a server then listened on another address than its command said.
// After "--" nothing is a flag, as everywhere.
func oneArgument(fs *flag.FlagSet, args []string) (string, error) {
	var plain []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, plain = args[:i], args[i+1:]
	}
	var found []string
	for {
		if err := fs.Parse(args); err != nil {
			return "", err
		}
		if fs.NArg() == 0 {
			break
		}
		found, args = append(found, fs.Arg(0)), fs.Args()[1:]
	}
	switch found = append(found, plain...); len(found) {
	case 0:
		return "", nil
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("cairo %s takes one argument: %q and %q are two", fs.Name(), found[0], found[1])
}

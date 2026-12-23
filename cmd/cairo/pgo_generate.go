//go:build pgo_generate

package main

// The binary that scripts/build-static.sh builds with PHP_PGO=generate, to
// train on (scripts/pgo-train): its PHP counts what its code runs (gcc's
// -fprofile-generate), and gcc writes the counts when libc's exit() runs,
// which a Go program never calls. So they are written here, as the server or
// `cairo php` ends, when no PHP thread runs any more. No other build has this
// file, and the build of any other binary fails where gcc's counting code is
// in it.

/*
extern void __gcov_dump(void);
*/
import "C"

func init() {
	beforeExit = func() { C.__gcov_dump() }
}

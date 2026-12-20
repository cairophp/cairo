package sapi

/*
#include "hugepages.h"
*/
import "C"

import (
	"time"

	"github.com/cairophp/cairo/internal/core"
)

// Huge pages for opcache's memory. The CPU finds the memory behind an
// address in a small cache, which covers 512 times more with pages of 2 MiB
// than with pages of 4 KiB, and a framework's request walks through megabytes
// of compiled scripts and of the JIT's code: with that memory on huge pages a
// Laravel request measured 6% less CPU and a Symfony page 2 to 3%
// (cairophp/benchmarks, IMPROVEMENTS.md, step 48).
//
// PHP has opcache.huge_code_pages for PHP's own code only, and turns it on by
// the name of the SAPI, which is not Cairo's. So Cairo asks the kernel
// itself, for the part of that memory that is in use (hugepages.c), while the
// server runs: opcache fills as requests come.
//
// The binary's own code is moved onto huge pages before Go starts, by a
// constructor that reads the same switches (hugecode.c).
//
// Not PHP's heaps (USE_ZEND_ALLOC_HUGE_PAGES): with opcache's memory on huge
// pages already, they measured nothing more on a Laravel, a Symfony or a
// plain PHP page, for 2 to 4 MiB of memory a thread.

var hugePages bool

// HugePages turns huge pages on for the server that is about to start.
func HugePages() {
	hugePages = true
}

// HugeCodeAsked says whether Cairo's code was moved for a server with huge
// pages on, which a constructor decides before Go's runtime starts, from the
// command line as it reads it (hugecode.c), and whether this build moves
// code at all. The command asks, to say when its flags say otherwise.
func HugeCodeAsked() (on, known bool) {
	asked := C.cairo_hugecode_asked()
	return asked == 1, asked >= 0
}

func init() {
	core.RegisterStart(func(e *core.Engine) error {
		if hugePages {
			go collapseShared(e.Stopping())
		}
		return nil
	})
}

// collapseShared makes huge pages of the shared memory that is in use: after
// a second, then twice as long each time up to a minute, because an app
// compiles most of its code in its first requests and little afterwards. It
// ends with the engine, or when the kernel cannot make them.
func collapseShared(stopping <-chan struct{}) {
	wait := time.Second
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-stopping:
			return
		case <-timer.C:
		}
		if C.cairo_hugepages_collapse() < 0 {
			return
		}
		wait = min(2*wait, time.Minute)
		timer.Reset(wait)
	}
}

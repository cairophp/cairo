package sapi

/*
#include "extension.h"
*/
import "C"

import (
	"time"

	"github.com/cairophp/cairo/internal/core"
)

// Where the binary allocates with mimalloc (the static binary on musl), the
// memory that threads freed is given back to the system every 10 s: mimalloc
// does so only on the slow path of an allocation, which the threads of a
// server seldom take, so a burst of large answers left their buffers with
// the process for good (24 MB on a server that was idle after it). Not
// forced: only what has been free for mimalloc's purge delay goes, so
// buffers that the requests use all the time are not given back and faulted
// in again (a purge at every free cost answers of 100 KiB half again their
// CPU). A thread that ends trims on its own (internal/core/alloc_trim.c).

const allocTrimEvery = 10 * time.Second

func init() {
	core.RegisterStart(startAllocTrim)
}

func startAllocTrim(e *core.Engine) error {
	if C.cairo_alloc_trims() {
		go trimAlloc(e.Stopping(), allocTrimEvery, func() { C.cairo_alloc_trim(false) })
	}
	return nil
}

// trimAlloc calls trim every period until stopping is closed.
func trimAlloc(stopping <-chan struct{}, period time.Duration, trim func()) {
	tick := time.NewTicker(period)
	defer tick.Stop()
	for {
		select {
		case <-stopping:
			return
		case <-tick.C:
			trim()
		}
	}
}

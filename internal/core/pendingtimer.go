//go:build !go1.28

package core

import "time"

// pendingTimer is how long a stop of the world can wait for a thread that
// the runtime missed.
//
// Before Go 1.28 the runtime looks once at the threads that are in a system
// call or in C when it stops the world (for a collection, and for
// runtime.GOMAXPROCS, which Start calls), and that look can miss one: a
// thread that is on its way into C just then, and one that the runtime's
// monitor is looking at in the same moment. The stop then waits until that
// thread comes back to Go or the monitor takes its place away, and during a
// stop the monitor sleeps until the next timer of Go's, a minute where
// there is none, and can need two looks. Here a thread stays in C for as
// long as it has reason to: the one that booted PHP rests there until the
// server stops, the goroutine that waits for the boot (bootThread, RunCLI)
// waits there while the boot calls into Go and waits for the world in turn,
// and a PHP thread with nothing to do sleeps there. A server's start froze
// for one or two minutes that way. With one timer always pending the
// monitor looks again within its period. Go 1.28 looks again by itself
// while it waits, and has no need of this file.
const pendingTimer = time.Second

func init() { go keepTimerPending() }

// keepTimerPending runs for the life of the process: `cairo php` and the
// engine both call into C before anything of theirs could start it.
func keepTimerPending() {
	for range time.Tick(pendingTimer) {
	}
}

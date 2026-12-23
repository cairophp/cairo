//go:build !go1.28

package core

import (
	"runtime"
	"strings"
	"testing"
)

// The freeze itself needs a thread slowed between two instructions of the
// runtime, which no test can ask for. This one fails when the guard is no
// longer started while the toolchain still needs it.
func TestATimerIsAlwaysPending(t *testing.T) {
	buf := make([]byte, 1<<20)
	stacks := string(buf[:runtime.Stack(buf, true)])
	if !strings.Contains(stacks, "core.keepTimerPending") {
		t.Fatal("no goroutine keeps a timer pending: before Go 1.28 a stop of the world can then wait a minute for a thread that is in C")
	}
}

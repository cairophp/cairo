package core

import (
	"os"
	"strings"
	"testing"
)

// A wait asks once whether its fiber may suspend, before it notes anything
// on the thread (begin() in parked.c), and then makes the switch alone
// (cairo_fiber_suspend_asked()). cairo_fiber_suspend() asks again: called
// there, a round trip between two fibers on a channel measured 671 ns where
// it is 643.
func TestAWaitAsksOnceWhetherItsFiberMaySuspend(t *testing.T) {
	code, err := os.ReadFile("parked.c")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(code), "cairo_fiber_suspend(") {
		t.Fatal("parked.c names cairo_fiber_suspend(), which asks again what begin() has asked: the switch after begin() is cairo_fiber_suspend_asked()")
	}
}

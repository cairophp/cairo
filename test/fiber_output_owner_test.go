package test

import "testing"

// A fiber that a handler makes itself (new Fiber) writes into the handler's
// output buffers, as a function it called would, also after it started a
// task, which ran with buffers of its own in between: what the handler
// echoes while the fiber's buffer is open goes into that one. And a buffer that
// such a fiber left open ends with its request: the next request and its
// tasks begin with none.
func TestAnAppFibersOutputIsItsHandlersAfterATask(t *testing.T) {
	s := serveRequestState(t, "", "CAIRO_MODE=fibers")
	for range 2 {
		body, err := s.fetch("/nested/task")
		if want := `{"page":"abce0","inner":"innerd"}`; err != nil || body != want {
			t.Fatalf("got %s (%v), want %s", body, err, want)
		}
	}
	if body, err := s.fetch("/nested/left"); err != nil || body != "ok" {
		t.Fatalf("got %q, %v", body, err)
	}
	for range 2 {
		body, err := s.fetch("/levels")
		if want := `{"handler":0,"task":[0,null]}`; err != nil || body != want {
			t.Fatalf("after a fiber left a buffer open, a request found %s (%v), want %s", body, err, want)
		}
	}
}

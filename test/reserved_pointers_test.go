package test

import (
	"sync"
	"testing"
)

// PHP has six reserved pointers for the whole process, and an extension
// that gets none (a tracer, a profiler, a debugger) cannot keep its data
// for a fiber. Cairo has one of them, whatever it keeps for a fiber itself:
// an extension that asks for four after it gets them all, with opcache's,
// and what it keeps in one for each fiber stays its own while Cairo's
// fibers wait and switch.
func TestCairoTakesOneReservedPointer(t *testing.T) {
	s := serveOnOneThread(t, "testdata/tracer-ext/server.php", testExtension(t, "tracer")...)
	body, err := s.fetch("/handles")
	if err != nil {
		t.Fatalf("%v\n%s", err, s.logs.String())
	}
	var handles []int
	decode(t, body, &handles)
	if len(handles) != 4 {
		t.Fatalf("the extension's reserved pointers: %s", body)
	}
	for _, h := range handles {
		if h < 0 {
			t.Fatalf("PHP had no reserved pointer left for an extension that asks for four: %v", handles)
		}
	}

	type counts struct {
		Before, After, Task int
		Kept                string
	}
	const n = 50
	bodies := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bodies[i], errs[i] = s.fetch("/wait")
		}()
	}
	wg.Wait()
	for i, body := range bodies {
		if errs[i] != nil {
			t.Fatalf("%v\n%s", errs[i], s.logs.String())
		}
		var c counts
		decode(t, body, &c)
		if c.Before < 1 || c.After <= c.Before || c.Task < 1 || c.Kept != "kept" {
			t.Fatalf("request %d, what the extension counted for its fibers: %+v", i, c)
		}
	}
}

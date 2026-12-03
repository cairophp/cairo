package test

import (
	"encoding/json"
	"testing"
)

// The deadline stops code before whichever opcode is next. PHP cleans up
// after an exception as if that opcode had begun, and frees what it was to
// store: the next part of an interpolated string, the next argument of a
// call. Requests that are stopped right there, by the exception and then by
// the unwind, leave the thread's memory whole: the thread serves on, with
// what it had.
func TestTheDeadlineStopsCodeBeforeAnOpcodeThatStores(t *testing.T) {
	_, fetch := startDeadline(t)
	const requests = 6
	for _, at := range []string{"part", "argument"} {
		for i := 0; i < requests; i++ {
			if code, body, _ := fetch("/between?given=some&at=" + at); code != 504 {
				t.Fatalf("at=%s, request %d: status %d (%q), want 504", at, i, code, body)
			}
		}
	}
	if code, body, _ := fetch("/ok"); code != 200 || body != "ok\n" {
		t.Fatalf("/ok after the stopped requests: %d %q", code, body)
	}
	_, raw, _ := fetch("/stats")
	var seen map[string]any
	if err := json.Unmarshal([]byte(raw), &seen); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	// A thread that had crashed would have started anew, with nothing seen.
	for _, at := range []string{"part", "argument"} {
		if seen["between_"+at] != float64(requests) {
			t.Errorf("at=%s: %v of %d requests were told of the deadline by the same thread: %s", at, seen["between_"+at], requests, raw)
		}
	}
}

package test

import (
	"encoding/json"
	"testing"
)

// Code that catches Context\DeadlineExceeded has 50 ms to clean up before
// it is unwound, whether a wait threw the exception at the deadline or the
// interrupt did in a loop: a cleanup of 20 ms runs to its end in both, and
// is not cut by the same exception thrown a second time.
func TestCleanupAfterTheDeadlineHasItsTime(t *testing.T) {
	_, fetch := startDeadline(t)
	for _, path := range []string{"/cleanup?in=wait&ms=20", "/cleanup?in=spin&ms=20", "/cleanup?in=wait&ms=2000", "/cleanup?in=spin&ms=2000"} {
		if code, body, _ := fetch(path); code != 504 {
			t.Errorf("%s: status %d (%q), want 504", path, code, body)
		}
	}
	// The thread is free again: the cleanups of 2 s were unwound.
	code, raw, took := fetch("/stats")
	if code != 200 || took.Seconds() > 1 {
		t.Fatalf("/stats after the cleanups: %d in %s", code, took)
	}
	var seen map[string]any
	if err := json.Unmarshal([]byte(raw), &seen); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	t.Logf("cleanups of 20 ms and of 2 s after a deadline: %s", raw)
	for _, in := range []string{"wait", "spin"} {
		if seen["cleanup_"+in+"_20"] != "done" {
			t.Errorf("in=%s: a cleanup of 20 ms ended as %v, want done: %s", in, seen["cleanup_"+in+"_20"], raw)
		}
		// Unwound after the time Go leaves between two interrupts, give or
		// take the one that was under way: not at once, and not never.
		if ms, ok := seen["cleanup_"+in+"_2000"].(float64); !ok || ms < 40 || ms > 500 {
			t.Errorf("in=%s: a cleanup of 2 s was cut after %v ms, want about 50: %s", in, seen["cleanup_"+in+"_2000"], raw)
		}
	}
}

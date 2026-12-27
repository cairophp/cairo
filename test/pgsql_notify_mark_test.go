package test

import (
	"encoding/json"
	"testing"
)

// getNotify() suspends the fiber that waits in it, and nothing else of that
// fiber: once two fibers of a thread have waited in it at the same time and
// come back, a wait of theirs that holds the thread (a read with the
// sockets' hooks off) holds it as it did before, in the same request and
// in the next.
func TestGetNotifyLeavesNoMarkOnItsFiber(t *testing.T) {
	pgsqlEnv(t)
	s := serveOnOneThread(t, "testdata/pgsql-notify/server.php")
	for _, path := range []string{"/read", "/read?overlap", "/read"} {
		body, err := s.fetch(path)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Read int `json:"read_ms"`
			Gap  int `json:"gap_ms"`
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("%s: %s: %v", path, body, err)
		}
		if got.Read < 350 || got.Gap < 300 {
			t.Errorf("%s: the read took %d ms and the thread's other task was kept for %d ms: the read did not hold the thread", path, got.Read, got.Gap)
		}
	}
}

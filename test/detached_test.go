package test

import (
	"net/http"
	"testing"
)

// A fatal error ends its PHP thread, and with it the work that went on there
// after an answer. What that work waited for in Go ends as well: a receive
// on a named channel that nobody waits in any more takes no message, and the
// next one is there for a request of the thread that started after it.
func TestADeadThreadsReceiveTakesNoMessage(t *testing.T) {
	needsMemoryLimit(t)
	s := serveOnOneThread(t, "testdata/detached/server.php")
	ask := func(path string) string {
		t.Helper()
		got, err := s.fetch(path)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	thread := ask("/thread")
	ask("/consume")
	ask("/send?job=first")
	waitUntil(t, "the work after the answer gets its message", func() bool { return ask("/seen") == "1" })

	resp, err := http.Get("http://" + s.addr + "/fatal")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 500 {
		t.Fatalf("/fatal: status %d", resp.StatusCode)
	}
	waitUntil(t, "a new PHP thread", func() bool { return ask("/thread") != thread })

	ask("/send?job=second")
	if got := ask("/take"); got != "second" {
		t.Errorf("the message sent after the restart: %q, want %q", got, "second")
	}
}

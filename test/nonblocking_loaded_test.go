package test

import (
	"testing"
	"time"
)

// A loaded extension that is known to hold the thread is listed with no
// line of the app, ext-sockets with a gate for each connection: 50
// requests that each wait 1s on a connection of their own, on one thread,
// finish in about 1s, tasks that share a connection each read their own
// answer, and the thread serves every other request meanwhile.
//
// What the app says comes over it: TestListedExtensionTakesTurns has the
// same extension take turns with a line of nonBlocking(), and
// TestBlockingReportNamesTheFunction has it block with blocking() and with
// Hook::LOADED off.
func TestLoadedExtensionIsListedWithNoLine(t *testing.T) {
	s := startNonblocking(t, "loaded")
	took, err := s.together(50, "/sockets/ask?secs=1&addr="+pongAfter(t), "pong")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("50 requests waiting 1s each in ext-sockets, with no line of the app, on one thread: %s", took.Round(time.Millisecond))
	if took > 2500*time.Millisecond {
		t.Errorf("took %s; the waits did not overlap", took.Round(time.Millisecond))
	}
	if body := s.whileWaiting(t, "/sockets/shared?addr="+linesAfter(t, 100*time.Millisecond)); body != `["re:a","re:b","re:c"]` {
		t.Errorf("three tasks on one connection: %s", body)
	}
}

package test

import (
	"strings"
	"testing"
)

// An answer that began with a flush() is on its way with its status and its
// headers, so the Response the handler returns then cannot be sent. The log
// says so; it says nothing where there was nothing to lose.
func TestAResponseAfterAFlushIsReported(t *testing.T) {
	s := serveOnOneThread(t, "testdata/flushed/server.php")
	const said = "the Response of a handler was not sent"
	for _, c := range []struct {
		path, body string
		lines      int
	}{{"/empty", "all", 0}, {"/nothing", "all", 0}, {"/lost", "begun", 1}} {
		if got, err := s.fetch(c.path); err != nil || got != c.body {
			t.Errorf("%s: %q, %v, want %q", c.path, got, err, c.body)
		}
		waitUntil(t, "the log line of a Response that was not sent", func() bool {
			return strings.Count(s.logs.String(), said) >= c.lines
		})
		if n := strings.Count(s.logs.String(), said); n != c.lines {
			t.Errorf("%s: %d lines say %q, want %d:\n%s", c.path, n, said, c.lines, s.logs.String())
		}
	}
}

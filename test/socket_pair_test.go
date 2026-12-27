package test

import (
	"testing"
	"time"
)

// A socket pair is a pipe in both directions, and PHP's stream functions
// wait on its ends as they wait on a pipe: with the fiber, and for as long
// as the stream's own timeout says.
func TestSocketPairWaitsSuspendOnlyTheFiber(t *testing.T) {
	s := serveOnOneThread(t, "testdata/socket-pair/server.php")

	body, err := s.fetch("/talk")
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"got":["ONE","TWO","THREE"],"echoed":3}`; body != want {
		t.Errorf("/talk answered %s, want %s", body, want)
	}

	for path, want := range map[string]string{
		"/quiet?ms=500": `{"read":false,"timed_out":true,"kept":true}`,
		"/child?ms=500": `{"out":"done","exit":0}`,
	} {
		if got := s.whileWaiting(t, path); got != want {
			t.Errorf("%s answered %s, want %s", path, got, want)
		}
		took, err := s.together(20, path, want)
		if err != nil {
			t.Fatal(err)
		}
		if took < 450*time.Millisecond || took > 2*time.Second {
			t.Errorf("20 requests of %s at once took %s, want about half a second", path, took.Round(time.Millisecond))
		}
	}
}

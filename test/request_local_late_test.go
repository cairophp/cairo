package test

import (
	"testing"
	"time"
)

// A request-local static is registered before the thread's first request.
// One that comes while a request's values still exist is refused, also from
// a destructor that runs as those values are let go of, after the request:
// the stores of the requests there are have no place for it.
func TestRequestLocalRegisteredFromADestructorIsRefused(t *testing.T) {
	s := serveOnOneThread(t, "testdata/local-late/server.php")
	for range 3 {
		if body, err := s.fetch("/leave"); err != nil || body != "ok" {
			t.Fatalf("got %q, %v", body, err)
		}
	}
	const refused = `"request-local statics must be registered before the server starts"`
	if err := waitForAnswer("http://"+s.addr+"/log", "["+refused+","+refused+","+refused+"]", 5*time.Second); err != nil {
		t.Error(err)
	}
}

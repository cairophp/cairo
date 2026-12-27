package test

import (
	"testing"
	"time"
)

// A task that goes on after its request (withoutCancel()) runs with the
// request's values, and so does a task that it starts once the request is
// over: that one is the request's too.
func TestATaskStartedAfterItsRequestHasTheRequestsValues(t *testing.T) {
	addr := startRequestLocal(t, "fibers")
	for _, name := range []string{"acme", "other"} {
		if body := fetchBody(t, "http://"+addr+"/late?name="+name); string(body) != "ok" {
			t.Fatalf("got %q", body)
		}
	}
	if err := waitForAnswer("http://"+addr+"/late/read", `["acme, acme","other, other"]`, 5*time.Second); err != nil {
		t.Error(err)
	}
}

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

package test

import (
	"strings"
	"testing"
)

// In isolated mode a request that no PHP thread has taken yet is in flight
// too: the number an alert on a full server watches.
func TestInFlightCountsTheQueueOfIsolatedMode(t *testing.T) {
	s := serveOnOneThread(t, "testdata/in-flight/server.php")
	inFlight := func(want string) func() bool {
		return func() bool {
			got, err := s.fetch("/metrics")
			if err != nil {
				t.Fatal(err)
			}
			return strings.Contains(got, "\ncairo_php_requests_in_flight "+want+"\n")
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.together(3, "/wait", "waited")
		done <- err
	}()
	waitUntil(t, "3 requests in flight: one that runs and two that wait", inFlight("3"))
	if err := <-done; err != nil {
		t.Error(err)
	}
	waitUntil(t, "no request in flight after the last answer", inFlight("0"))
}

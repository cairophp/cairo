package test

import (
	"net/http"
	"sync"
	"testing"
	"time"
)

// stoppedPool serves examples/pool/stopped.php on one PHP thread: a pool of
// two connections, and a deadline of 0.5 s for every request.
type stoppedPool struct{ nonblockingServer }

func startStoppedPool(t *testing.T) stoppedPool {
	t.Helper()
	return stoppedPool{serveOnOneThread(t, "../examples/pool/stopped.php")}
}

// status is the status of path's answer, however long the stop takes.
func (s stoppedPool) status(t *testing.T, path string) int {
	t.Helper()
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get("http://" + s.addr + path)
	if err != nil {
		t.Fatalf("GET %s: %v\n%s", path, err, s.logs.String())
	}
	resp.Body.Close()
	return resp.StatusCode
}

type stoppedStats struct {
	Open, Idle, Waiting, Opened, Deferred int
}

// stats waits for the thread, which runs a stopped request on until the
// stop finds it in the app's own code, and reads the counts of a pool.
func (s stoppedPool) stats(t *testing.T, of string) stoppedStats {
	t.Helper()
	var stats stoppedStats
	var err error
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		var body string
		if body, err = s.fetch("/stats?of=" + of); err == nil {
			decode(t, body, &stats)
			return stats
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal(err)
	return stats
}

// A connection taken under a context of Context::run() is the fiber's: it
// goes back when the request ends, and what the request deferred there runs.
func TestPoolUnderRun(t *testing.T) {
	s := startStoppedPool(t)
	var got struct{ Inside, After int }
	for i := 1; i <= 5; i++ {
		body, err := s.fetch("/scoped")
		if err != nil {
			t.Fatalf("request %d of a pool of two: %v", i, err)
		}
		decode(t, body, &got)
		if got.Inside != 1 || got.After != 1 {
			t.Fatalf("request %d: got %+v, want the first connection inside run() and after it", i, got)
		}
	}
	if stats := s.stats(t, "pool"); stats.Open != 1 || stats.Idle != 1 || stats.Deferred != 5 {
		t.Fatalf("stats %+v, want one connection, idle, and 5 deferred calls", stats)
	}

	// The context ran out while the connection was in use: nobody knows
	// what it is in the middle of, so it is not the fiber's any more, and
	// not the next request's either.
	body, err := s.fetch("/scoped?late")
	if err != nil {
		t.Fatal(err)
	}
	decode(t, body, &got)
	if got.Inside != 1 || got.After != 2 {
		t.Fatalf("got %+v, want a new connection after the context ended", got)
	}
	if stats := s.stats(t, "pool"); stats.Open != 1 || stats.Idle != 1 || stats.Opened != 2 {
		t.Fatalf("stats %+v, want the first connection dropped and the second idle", stats)
	}
}

// A request stopped at its deadline in code that catches everything is
// unwound past every finally. The connection it had is dropped and its
// place in the pool is free, wherever the stop found the code.
func TestPoolKeepsCountWhenStopped(t *testing.T) {
	for _, in := range []string{"callback", "factory", "pool"} {
		t.Run(in, func(t *testing.T) {
			s := startStoppedPool(t)
			of := "pool"
			if in == "factory" {
				of = "never"
			}
			for i := 1; i <= 3; i++ { // one more than the pool has
				if status := s.status(t, "/stuck?in="+in); status != 504 {
					t.Fatalf("request %d: status %d, want 504\n%s", i, status, s.logs.String())
				}
				if stats := s.stats(t, of); stats.Open != stats.Idle || stats.Waiting != 0 {
					t.Fatalf("after request %d: %+v, want no connection out", i, stats)
				}
			}
			if _, err := s.fetch("/scoped"); err != nil {
				t.Fatalf("the pool after the stops: %v", err)
			}
		})
	}
}

// Thirty requests for two connections, each of which holds one for longer
// than the others can wait: connections are handed to requests that are
// past their deadline. None is lost on the way.
func TestPoolKeepsCountUnderDeadlines(t *testing.T) {
	s := startStoppedPool(t)
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Get("http://" + s.addr + "/busy")
			if err == nil {
				resp.Body.Close()
			}
		}()
	}
	wg.Wait()
	stats := s.stats(t, "pool")
	if stats.Open != stats.Idle || stats.Open > 2 || stats.Waiting != 0 {
		t.Fatalf("stats %+v, want every connection back or dropped\n%s", stats, s.logs.String())
	}
	if _, err := s.fetch("/busy"); err != nil {
		t.Fatalf("the pool afterwards: %v", err)
	}
}

// A request that keeps a pool's one connection while a task of its own waits
// for one gets none back. The wait has no time of its own: it ends at the
// request's deadline, and the connection and the waiter's place are free.
func TestPoolWaitEndsWithItsRequest(t *testing.T) {
	s := startStoppedPool(t)
	for i := 1; i <= 3; i++ {
		if status := s.status(t, "/circle"); status != 504 {
			t.Fatalf("request %d: status %d, want 504\n%s", i, status, s.logs.String())
		}
		var stats stoppedStats
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if stats = s.stats(t, "patient"); stats.Open == 0 && stats.Waiting == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("after request %d: %+v, want no connection out and nobody waiting\n%s", i, stats, s.logs.String())
			}
		}
	}
}

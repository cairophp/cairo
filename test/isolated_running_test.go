package test

import (
	"fmt"
	"os"
	"os/exec"
	"sort"
	"sync"
	"testing"
	"time"
)

// startRunning serves the isolated example with threads request threads, of
// which one runs a request at a time, and returns its address.
func startRunning(t *testing.T, threads string, env ...string) string {
	t.Helper()
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "../examples/isolated/server.php", "--threads", threads, "--offload-threads", "1")
	cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_MAX_RUNNING=1"), env...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return addr
}

// spun is when a request of /spin computed, in nanoseconds of one clock.
type spun struct{ From, Until int64 }

// spins makes n requests at once that each compute for ms milliseconds, and
// fails when two of them computed at the same time.
func spins(t *testing.T, addr string, ms, n int) {
	t.Helper()
	got := together[spun](t, n, func(int) string { return fmt.Sprintf("http://%s/spin?ms=%d", addr, ms) })
	if t.Failed() {
		return
	}
	sort.Slice(got, func(i, j int) bool { return got[i].From < got[j].From })
	for i := 1; i < len(got); i++ {
		if got[i].From < got[i-1].Until {
			t.Fatalf("two requests computed at once with maxRunning(1): one until %d, the next from %d", got[i-1].Until, got[i].From)
		}
	}
}

// holds makes n requests at once that each sleep for ms milliseconds.
func holds(t *testing.T, addr string, ms, n int) {
	t.Helper()
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() { fetchBody(t, fmt.Sprintf("http://%s/hold?ms=%d", addr, ms)) })
	}
	wg.Wait()
}

// Isolated mode, 8 threads of which one runs at a time: requests that
// compute run one after another, whichever threads they are given to.
func TestIsolatedMaxRunningBoundsWhatComputes(t *testing.T) {
	spins(t, startRunning(t, "8"), 40, 16)
}

// 50 requests each sleep 1 s on 64 threads of which one runs at a time: a
// thread that waits gives its place away, so they take about 1 s together,
// and a request that computes meanwhile is not kept waiting for them.
func TestIsolatedMaxRunningWaitsGiveTheirPlace(t *testing.T) {
	addr := startRunning(t, "64")
	start := time.Now()
	var wg sync.WaitGroup
	wg.Go(func() { holds(t, addr, 1000, 50) })
	time.Sleep(300 * time.Millisecond) // the 50 sleep
	one := time.Now()
	spins(t, addr, 10, 1)
	if took := time.Since(one); took > 500*time.Millisecond {
		t.Errorf("a request waited %s for a place while every thread slept", took.Round(time.Millisecond))
	}
	wg.Wait()
	took := time.Since(start)
	t.Logf("50 requests that sleep 1 s, on 64 threads of which 1 runs at a time: %s", took.Round(time.Millisecond))
	if took > 3*time.Second {
		t.Fatalf("took %s: the threads that slept kept their places", took)
	}
}

// The count of the threads that run stays true while threads are replaced
// (maxRequests(5)) under requests that wait and requests that compute: were
// it to drift up, no request would begin any more, and down, two would
// compute at once.
func TestIsolatedMaxRunningWhileThreadsAreReplaced(t *testing.T) {
	addr := startRunning(t, "4", "CAIRO_MAX_REQUESTS=5")
	for range 10 {
		var wg sync.WaitGroup
		wg.Go(func() { holds(t, addr, 20, 12) })
		wg.Go(func() { spins(t, addr, 2, 12) })
		wg.Wait()
	}
	spins(t, addr, 20, 12)
}

// A thread that ends with its request (exit() in it, or in what it left
// for after its answer) had a place among the threads that run, and the
// place is free again: with one place, a place that was lost would be the
// last request that ever began.
func TestIsolatedMaxRunningWhenThreadsEnd(t *testing.T) {
	fetch := serveSupervise(t, []string{"--threads", "4", "--offload-threads", "1"}, "CAIRO_CONCURRENCY=isolated", "CAIRO_MAX_RUNNING=1")
	for range 5 {
		var wg sync.WaitGroup
		for _, path := range []string{"/exit", "/exit/after", "/slow", "/boot", "/boot", "/boot", "/boot"} {
			wg.Go(func() {
				if code, body := fetch(path); code != 200 && path != "/exit" {
					t.Errorf("%s beside threads that end: status %d (%q)", path, code, body)
				}
			})
		}
		wg.Wait()
	}
	for range 20 {
		if code, body := fetch("/boot"); code != 200 {
			t.Fatalf("/boot after the threads ended: status %d (%q)", code, body)
		}
	}
}

package test

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// startDeadline serves examples/deadline on one PHP thread with a deadline
// of 0.5 s, and returns its base URL and what gets a path of it: the status,
// the body and how long it took.
func startDeadline(t *testing.T) (string, func(path string) (int, string, time.Duration)) {
	t.Helper()
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "../examples/deadline/server.php", "--threads", "1", "--offload-threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_TIMEOUT=0.5")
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
	client := &http.Client{Timeout: 10 * time.Second}
	return "http://" + addr, func(path string) (int, string, time.Duration) {
		start := time.Now()
		resp, err := client.Get("http://" + addr + path)
		if err != nil {
			t.Errorf("GET %s: %v", path, err)
			return 0, "", 0
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), time.Since(start)
	}
}

// Middleware::timeout() on one PHP thread: requests stuck in CPU loops (one
// catching every exception, one inside an async() task) are stopped at the
// deadline with 504, and the thread serves the next request right away.
func TestHardDeadlineStopsPHP(t *testing.T) {
	_, fetch := startDeadline(t)

	if code, _, _ := fetch("/ok"); code != 200 {
		t.Fatalf("/ok: %d", code)
	}
	start := time.Now()
	var wg sync.WaitGroup
	for _, path := range []string{"/spin", "/spin-catch", "/spin-async"} {
		wg.Add(1)
		go func(path string) {
			defer wg.Done()
			if code, body, took := fetch(path); code != 504 || took > 2*time.Second {
				t.Errorf("%s: status %d after %s (%q), want 504 at the deadline", path, code, took, body)
			}
		}(path)
	}
	wg.Wait()

	// The thread was freed: a fast request answers (a stuck one never would;
	// 2 s leaves room for a slow CI machine).
	if code, _, took := fetch("/ok"); code != 200 || took > 2*time.Second {
		t.Fatalf("/ok after the stuck requests: %d in %s", code, took)
	}
	t.Logf("3 CPU-bound requests stopped at a 0.5s deadline on 1 PHP thread; all answered in %s", time.Since(start).Round(time.Millisecond))

	// Alone, so each runs its try block before its deadline. Queued behind
	// the others on the one thread, a request starts at about its deadline,
	// and the stop that is already pending lands before its try block.
	for _, path := range []string{"/spin", "/spin-catch", "/spin-async"} {
		if code, _, _ := fetch(path); code != 504 {
			t.Errorf("%s alone: status %d, want 504", path, code)
		}
	}

	_, raw, _ := fetch("/stats")
	var seen map[string]any
	if err := json.Unmarshal([]byte(raw), &seen); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if seen["spin"] != true {
		t.Errorf("/spin did not run its finally block: %s", raw)
	}
	if seen["caught"] != `Cairo\Context\DeadlineExceeded` {
		t.Errorf("/spin-catch caught %v, want Cairo\\Context\\DeadlineExceeded: %s", seen["caught"], raw)
	}
	if n, _ := seen["spin_catch"].(float64); n < 1 {
		t.Errorf("/spin-catch did not catch and carry on before it was stopped: %s", raw)
	}
	if seen["async"] != `Cairo\Context\DeadlineExceeded` {
		t.Errorf("/spin-async: the request saw %v: %s", seen["async"], raw)
	}
}

// A client that leaves before the deadline ends its request as canceled.
// The deadline still stops the code, which never waits and so never learns
// that nobody is there: the thread serves the next request at the deadline,
// not when the loop gives up by itself.
func TestHardDeadlineAfterTheClientLeft(t *testing.T) {
	base, fetch := startDeadline(t)
	gone := &http.Client{Timeout: 100 * time.Millisecond}
	if resp, err := gone.Get(base + "/spin-left?for=4"); err == nil {
		resp.Body.Close()
		t.Fatal("/spin-left answered a client that waits 0.1 s")
	}
	if code, _, took := fetch("/ok"); code != 200 || took > 2*time.Second {
		t.Fatalf("/ok behind a request whose client left: %d in %s", code, took)
	}
	if _, raw, _ := fetch("/stats"); !strings.Contains(raw, `"left":"Cairo\\Context\\DeadlineExceeded"`) {
		t.Errorf("the loop was not stopped at its deadline: %s", raw)
	}
}

// Code in a fiber that the app made itself (new Fiber) is the request's as
// the handler is, and stops at its deadline: a loop, a loop that catches
// everything, and PHP's own sleep and read, which wait with the thread
// there.
func TestHardDeadlineInAFiberOfTheApp(t *testing.T) {
	peer, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	go func() {
		for {
			conn, err := peer.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { conn.Close() }) // never writes
		}
	}()
	_, fetch := startDeadline(t)
	for _, in := range []string{"loop", "catch", "sleep", "read"} {
		path := "/fiber?in=" + in + "&peer=" + url.QueryEscape(peer.Addr().String())
		if code, body, took := fetch(path); code != 504 || took > 2*time.Second {
			t.Errorf("%s: status %d after %s (%q), want 504 at the deadline", path, code, took, body)
		}
		if code, _, took := fetch("/ok"); code != 200 || took > 300*time.Millisecond {
			t.Errorf("/ok after %s: %d in %s", path, code, took)
		}
	}
	_, raw, _ := fetch("/stats")
	var seen map[string]any
	if err := json.Unmarshal([]byte(raw), &seen); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	for _, key := range []string{"fiber_loop", "fiber_catch", "fiber_sleep", "fiber_read"} {
		if seen[key] != `Cairo\Context\DeadlineExceeded` {
			t.Errorf("%s saw %v, want Cairo\\Context\\DeadlineExceeded: %s", key, seen[key], raw)
		}
	}
}

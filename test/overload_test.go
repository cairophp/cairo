package test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"
)

// overloadModes are the two places a request waits in: for the one thread
// of isolated mode, and for the one place in flight of fiber mode.
var overloadModes = map[string][]string{
	"isolated":      {"MODE=isolated"},
	"max in flight": {"MAX_IN_FLIGHT=1"},
}

// startOverload serves examples/overload on one PHP thread and returns its
// address.
func startOverload(t *testing.T, env ...string) string {
	t.Helper()
	return serveOverload(t, "1", env...)
}

// serveOverload serves examples/overload on that many PHP threads.
func serveOverload(t *testing.T, threads string, env ...string) string {
	t.Helper()
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "../examples/overload/server.php", "--threads", threads, "--offload-threads", "1")
	cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+addr), env...)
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

// work asks for a page that keeps the thread for ms milliseconds, under
// ctx, and returns the answer's status and Retry-After; 0 when ctx ended
// first.
func work(ctx context.Context, addr, name string, ms string) (int, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/work?name="+name+"&ms="+ms, nil)
	if err != nil {
		return 0, ""
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, ""
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, resp.Header.Get("Retry-After")
}

// began is the requests that began on the server's thread, in their order.
func began(t *testing.T, addr string) []string {
	t.Helper()
	resp, err := http.Get("http://" + addr + "/began")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var names []string
	if err := json.NewDecoder(resp.Body).Decode(&names); err != nil {
		t.Fatal(err)
	}
	return names
}

// holdAndQueue has one request hold the thread for 900 ms and the named ones
// arrive behind it, 50 ms apart, and returns the order in which all of them
// began.
func holdAndQueue(t *testing.T, addr string, names ...string) []string {
	t.Helper()
	done := make(chan int, 1+len(names))
	go func() { s, _ := work(context.Background(), addr, "hold", "900"); done <- s }()
	for _, name := range names {
		time.Sleep(50 * time.Millisecond) // they arrive in this order
		go func() { s, _ := work(context.Background(), addr, name, "10"); done <- s }()
	}
	for range 1 + len(names) {
		if s := <-done; s != http.StatusOK {
			t.Fatalf("a request was answered %d, want 200", s)
		}
	}
	return began(t, addr)
}

// Under overload the newest request goes first: three requests wait behind
// one that holds the thread for 900 ms, and when it is free the oldest has
// waited past the 200 ms of newestFirstAfter(), so they run newest first.
// With the setting at 0 they run in the order they came.
func TestNewestWaitingRequestGoesFirst(t *testing.T) {
	for mode, env := range overloadModes {
		t.Run(mode, func(t *testing.T) {
			addr := startOverload(t, append(env, "NEWEST_FIRST_AFTER=0.2")...)
			if got, want := holdAndQueue(t, addr, "a", "b", "c"), []string{"hold", "c", "b", "a"}; !slices.Equal(got, want) {
				t.Errorf("the requests began in the order %v, want %v", got, want)
			}
		})
		t.Run(mode+", oldest first", func(t *testing.T) {
			addr := startOverload(t, append(env, "NEWEST_FIRST_AFTER=0")...)
			if got, want := holdAndQueue(t, addr, "a", "b", "c"), []string{"hold", "a", "b", "c"}; !slices.Equal(got, want) {
				t.Errorf("the requests began in the order %v, want %v", got, want)
			}
		})
	}
}

// Every fourth turn is the oldest request's while the newest goes first, so
// that a client that waits for its answer gets it, however long the
// overload lasts.
func TestOldestWaitingRequestHasItsTurns(t *testing.T) {
	for mode, env := range overloadModes {
		t.Run(mode, func(t *testing.T) {
			addr := startOverload(t, append(env, "NEWEST_FIRST_AFTER=0.2")...)
			got := holdAndQueue(t, addr, "a", "b", "c", "d", "e", "f", "g", "h", "i")
			if want := []string{"hold", "i", "h", "g", "a", "f", "e", "d", "b", "c"}; !slices.Equal(got, want) {
				t.Errorf("the requests began in the order %v, want %v", got, want)
			}
		})
	}
}

// Where clients give up while they wait, the oldest is the one that is about
// to: a request whose client left takes the oldest's next turn, which is the
// newest's then.
func TestRequestThatLeftTakesATurnFromTheOldest(t *testing.T) {
	for mode, env := range overloadModes {
		t.Run(mode, func(t *testing.T) {
			addr := startOverload(t, append(env, "NEWEST_FIRST_AFTER=0.2")...)
			go func() {
				time.Sleep(25 * time.Millisecond) // the thread is held now
				ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
				defer cancel()
				work(ctx, addr, "gone", "10")
			}()
			got := holdAndQueue(t, addr, "a", "b", "c", "d", "e", "f", "g", "h", "i")
			if want := []string{"hold", "i", "h", "g", "f", "e", "d", "c", "a", "b"}; !slices.Equal(got, want) {
				t.Errorf("the requests began in the order %v, want %v", got, want)
			}
		})
	}
}

// A request that has waited maxQueueWait() is refused with a 503 and
// Retry-After at that moment, not when the thread is free, and is never
// run. The server serves on.
func TestRequestThatWaitedTooLongIsRefused(t *testing.T) {
	for mode, env := range overloadModes {
		t.Run(mode, func(t *testing.T) {
			addr := startOverload(t, append(env, "MAX_QUEUE_WAIT=0.2")...)
			held := make(chan int, 1)
			go func() { s, _ := work(context.Background(), addr, "hold", "1000"); held <- s }()
			time.Sleep(50 * time.Millisecond) // the thread is held now

			start := time.Now()
			status, retry := work(context.Background(), addr, "late", "10")
			took := time.Since(start)
			if status != http.StatusServiceUnavailable || retry != "1" {
				t.Errorf("the request that waited got %d with Retry-After %q, want 503 with 1", status, retry)
			}
			if took < 150*time.Millisecond || took > 700*time.Millisecond {
				t.Errorf("it was refused after %s, want after about 200 ms", took.Round(time.Millisecond))
			}
			if s := <-held; s != http.StatusOK {
				t.Errorf("the request that held the thread got %d, want 200", s)
			}
			if s, _ := work(context.Background(), addr, "after", "10"); s != http.StatusOK {
				t.Errorf("a request after the overload got %d, want 200", s)
			}
			if got, want := began(t, addr), []string{"hold", "after"}; !slices.Equal(got, want) {
				t.Errorf("the requests that began: %v, want %v", got, want)
			}
		})
	}
}

// A request whose client left while it waited is never begun, in any mode:
// in fiber mode with no cap it waits in its thread's inbox, where it used
// to begin once the thread was free, for nobody.
func TestWaitingRequestWhoseClientLeftIsNotBegun(t *testing.T) {
	// The request that holds the thread computes: with time slices the one
	// behind it would begin beside it.
	modes := map[string][]string{"fibers": {"CAIRO_TIME_SLICE=0"}}
	for mode, env := range overloadModes {
		modes[mode] = env
	}
	for mode, env := range modes {
		t.Run(mode, func(t *testing.T) {
			addr := startOverload(t, env...)
			held := make(chan int, 1)
			go func() { s, _ := work(context.Background(), addr, "hold", "600"); held <- s }()
			time.Sleep(50 * time.Millisecond) // the thread is held now

			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			if s, _ := work(ctx, addr, "gone", "300"); s != 0 {
				t.Fatalf("the request behind the held thread was answered %d within 100 ms", s)
			}
			if s := <-held; s != http.StatusOK {
				t.Errorf("the request that held the thread got %d, want 200", s)
			}
			if s, _ := work(context.Background(), addr, "after", "10"); s != http.StatusOK {
				t.Errorf("a request after it got %d, want 200", s)
			}
			if got, want := began(t, addr), []string{"hold", "after"}; !slices.Equal(got, want) {
				t.Errorf("the requests that began: %v, want %v", got, want)
			}
		})
	}
}

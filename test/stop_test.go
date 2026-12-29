package test

import (
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ended waits until cmd has ended by itself, and returns its status.
func ended(t *testing.T, cmd *exec.Cmd, within time.Duration) int {
	t.Helper()
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
		return cmd.ProcessState.ExitCode()
	case <-time.After(within):
		t.Fatalf("the server still runs %s after the signal", within)
		return -1
	}
}

// A stop signal that comes while a server stops to start anew in place stops
// it: the new process would serve on, and whoever stopped it would wait until
// it is killed.
func TestAStopDuringARestartStops(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			app := startReload(t, "--threads", "1", "--watch")
			rest := app.slow("2")
			app.declare("/added", "added")
			app.logged("restarting in place", 1)
			if err := app.cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			rest() // the stream, which a server that stops ends
			if status := ended(t, app.cmd, 8*time.Second); status != 0 {
				t.Errorf("exit status %d, want 0", status)
			}
			if n := strings.Count(app.logs.String(), "http server listening"); n != 1 {
				t.Errorf("%d servers have listened, want the first alone", n)
			}
		})
	}
}

// The servers of an app stop together. The second one took new requests for
// as long as the first had one in flight, and what it took last was cut.
func TestServersStopTogether(t *testing.T) {
	first, second := freeAddr(), freeAddr()
	cmd := exec.Command(cairoBin, "serve", "testdata/two-servers/server.php", "--threads", "1", "--offload-threads", "1", "--grace", "20s")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+first, "CAIRO_HTTP2="+second)
	logs := &syncBuffer{}
	cmd.Stdout, cmd.Stderr = os.Stderr, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for _, addr := range []string{first, second} {
		if err := waitFor(addr, 10*time.Second); err != nil {
			t.Fatalf("%v\n%s", err, logs.String())
		}
	}

	type answer struct {
		body string
		err  error
	}
	get := func(url string) <-chan answer {
		got := make(chan answer, 1)
		go func() {
			resp, err := http.Get(url)
			if err != nil {
				got <- answer{err: err}
				return
			}
			defer resp.Body.Close()
			b, err := io.ReadAll(resp.Body)
			got <- answer{string(b), err}
		}()
		return got
	}
	long, short := get("http://"+first+"/slow?seconds=4"), get("http://"+second+"/slow?seconds=2")
	time.Sleep(500 * time.Millisecond) // both are in PHP, or on their way there
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the second server takes no more connections", func() bool {
		c, err := net.Dial("tcp", second)
		if err == nil {
			c.Close()
		}
		return err != nil
	})
	select {
	case got := <-long:
		t.Fatalf("the second server took connections until the first one's request had ended (%q, %v)", got.body, got.err)
	default:
	}
	for name, got := range map[string]<-chan answer{"first": long, "second": short} {
		if a := <-got; a.err != nil || a.body != "slept" {
			t.Errorf("the request in flight on the %s server: %q, %v", name, a.body, a.err)
		}
	}
	if status := ended(t, cmd, 10*time.Second); status != 0 {
		t.Errorf("exit status %d, want 0", status)
	}
}

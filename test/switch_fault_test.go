package test

import (
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A fatal error at a fiber switch out of a fiber that has ended ends that
// thread's PHP as a fatal error does anywhere else: the thread is replaced
// and the server goes on answering. The tests' binary makes the error
// (probe.fail_switch).
func TestFatalErrorAtAFiberSwitchEndsOneThread(t *testing.T) {
	needsNative(t)
	addr := freeAddr()
	logs := &syncBuffer{}
	cmd := exec.Command(cairoBin, "serve", "testdata/switch-fault/server.php", "--threads", "1", "--offload-threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr)
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		<-exited
		if t.Failed() {
			t.Logf("server log:\n%s", logs.String())
		}
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	// A connection for each request: a client that keeps them can dial one
	// that it never uses (its last one came back meanwhile), and the server's
	// stop waits 5 s for a connection that has sent nothing (net/http).
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	if resp, err := client.Get("http://" + addr + "/fail"); err == nil {
		resp.Body.Close()
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		select {
		case err := <-exited:
			exited <- err
			t.Fatalf("the server ended: %v", err)
		default:
		}
		if resp, err := client.Get("http://" + addr + "/ok"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("no thread answered after the fatal error")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The server's log reaches the buffer through a pipe, after the answers.
	waitUntil(t, "the log telling of the fatal error", func() bool {
		return strings.Contains(logs.String(), "made by a test")
	})
}

// The same fatal error while server.php runs, before any request: the
// server does not start, and its log tells of the error.
func TestFatalErrorAtAFiberSwitchStopsTheBoot(t *testing.T) {
	needsNative(t)
	addr := freeAddr()
	logs := &syncBuffer{}
	cmd := exec.Command(cairoBin, "serve", "testdata/switch-fault/boot.php", "--threads", "1", "--offload-threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr)
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err == nil {
			t.Fatalf("the server ended cleanly; log:\n%s", logs.String())
		}
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		<-exited
		t.Fatalf("the server went on after the fatal error; log:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "made by a test") {
		t.Errorf("the log tells nothing of the fatal error:\n%s", logs.String())
	}
}

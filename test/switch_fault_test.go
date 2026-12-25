package test

import (
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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

// A fatal error at the fiber switch of a request that waits, out of its
// fiber as it goes to sleep or back into it as it wakes, is raised once the
// switch is made: the thread's PHP ends as after a fatal error anywhere else,
// on the thread's own stack and in no fiber. A shutdown function of the app
// still runs there, and closing the socket that another request waits on
// finds no fiber to hand over to.
func TestAShutdownFunctionAfterAFatalErrorAtAFiberSwitch(t *testing.T) {
	needsNative(t) // probe.fail_switch
	quiet := serveConns(t, func(c *net.TCPConn) { _, _ = io.Copy(io.Discard, c) })
	cases := []struct {
		name  string
		fail  string
		fiber string // the request's own, as the shutdown function finds it
	}{
		{"as the request goes to sleep", "/fail/asleep", "suspended"},
		{"as the request wakes", "/fail/awake", "ended"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			note := filepath.Join(t.TempDir(), "note")
			s := serveOnOneThread(t, "testdata/switch-fault/shutdown.php", "NOTE_FILE="+note, "QUIET="+quiet)
			base := "http://" + s.addr
			var beside sync.WaitGroup
			defer beside.Wait()
			beside.Add(1)
			go func() {
				defer beside.Done()
				if resp, err := http.Get(base + "/wait"); err == nil {
					resp.Body.Close() // a 500: its thread ended
				}
			}()
			if err := waitForAnswer(base+"/waiting", "1", 10*time.Second); err != nil {
				t.Fatalf("the request beside is not in its wait: %v\n%s", err, s.logs.String())
			}
			if resp, err := http.Get(base + c.fail); err == nil {
				resp.Body.Close()
			}
			want := "in no fiber\nthe request's fiber " + c.fiber + "\nclosed true\ndone\n"
			if got := fileWithin(note, want, 10*time.Second); got != want {
				t.Fatalf("the shutdown function noted %q, want %q\n%s", got, want, s.logs.String())
			}
			waitUntil(t, "the log telling of the fatal error", func() bool {
				return strings.Contains(s.logs.String(), "made by a test")
			})
			if err := waitForAnswer(base+"/ok", "ok\n", 10*time.Second); err != nil {
				t.Errorf("the server after the fatal error: %v\n%s", err, s.logs.String())
			}
		})
	}
}

package test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ignoredStart is cairo serve on testdata/sighandlers, started as a shell
// starts a background job: with SIGINT ignored.
type ignoredStart struct {
	base  string
	logs  *syncBuffer
	cmd   *exec.Cmd
	ended chan struct{} // closed once the server has ended, with err set
	err   error
}

// startWithInterruptIgnored runs the server on one PHP thread. sh ignores
// the signal and becomes the server, so the process is the server's own and
// starts with the signal ignored, which it takes back when it begins to
// listen for the signals that stop it. Its php.ini has PHP warn, as a
// request ends, of a handler that is not PHP's own, as a debug build of PHP
// does by itself.
func startWithInterruptIgnored(t *testing.T, env ...string) *ignoredStart {
	t.Helper()
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("zend.signal_check=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr()
	s := &ignoredStart{base: "http://" + addr, logs: &syncBuffer{}, ended: make(chan struct{})}
	s.cmd = exec.Command("sh", "-c", `trap "" INT; exec "$0" "$@"`,
		cairoBin, "serve", "testdata/sighandlers/server.php", "--threads", "1", "--offload-threads", "1", "--php-ini", ini)
	s.cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+addr), env...)
	s.cmd.Stdout, s.cmd.Stderr = s.logs, s.logs
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		s.err = s.cmd.Wait()
		close(s.ended)
	}()
	t.Cleanup(func() {
		_ = s.cmd.Process.Kill() // no-op once the server has ended
		<-s.ended
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, s.logs.String())
	}
	return s
}

// startsAgain is the ways a server's PHP starts a request while it serves.
var startsAgain = []struct {
	name  string
	env   []string
	again func(t *testing.T, s *ignoredStart)
}{
	{"a replaced thread", nil, func(t *testing.T, s *ignoredStart) {
		t.Helper()
		if resp, err := http.Get(s.base + "/exit"); err == nil {
			resp.Body.Close() // a 500: its thread ended
		}
		if err := waitForAnswer(s.base+"/ok", "ok\n", 10*time.Second); err != nil {
			t.Fatalf("the thread that replaces the one that ended: %v\n%s", err, s.logs.String())
		}
	}},
	{"classic mode", []string{"CAIRO_CONCURRENCY=classic"}, func(t *testing.T, s *ignoredStart) {
		t.Helper()
		for range 3 {
			if code, body := getBody(t, s.base+"/ok"); code != http.StatusOK {
				t.Fatalf("/ok: status %d: %s\n%s", code, body, s.logs.String())
			}
		}
	}},
}

// A server that started with SIGINT ignored takes the signal back as it
// begins to listen for it, and the signal stops the server from then on,
// also once its PHP has started requests again: the handlers of the
// process stay the ones that listen, and PHP, which installed none, looks
// for none of its own as a request ends.
func TestAnInterruptStopsAServerThatStartedWithItIgnored(t *testing.T) {
	for _, c := range startsAgain {
		t.Run(c.name, func(t *testing.T) {
			s := startWithInterruptIgnored(t, c.env...)
			c.again(t, s)
			if err := s.cmd.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			select {
			case <-s.ended:
				if s.err != nil {
					t.Errorf("cairo serve after the interrupt: %v\n%s", s.err, s.logs.String())
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("the server still runs 10 s after the interrupt\n%s", s.logs.String())
			}
			if logs := s.logs.String(); strings.Contains(logs, "zend_signal") {
				t.Errorf("PHP looked for signal handlers of its own:\n%s", logs)
			}
		})
	}
}

// Every signal handler of a server asks for the signal stack, also once its
// PHP has started requests again: Go's threads run code on stacks that have
// no room for a handler. The tests' binary says what the handlers ask for
// (probe.handlers_off_stack).
func TestEveryHandlerOfAServerAsksForTheSignalStack(t *testing.T) {
	needsNative(t)
	for _, c := range startsAgain {
		t.Run(c.name, func(t *testing.T) {
			s := startWithInterruptIgnored(t, c.env...)
			c.again(t, s)
			if code, body := getBody(t, s.base+"/handlers"); code != http.StatusOK || body != "[]" {
				t.Errorf("signals whose handler asks for no signal stack: status %d, %s, want []\n%s", code, body, s.logs.String())
			}
		})
	}
}

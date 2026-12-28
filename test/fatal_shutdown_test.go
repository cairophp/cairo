package test

import (
	"fmt"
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

// A fatal error ends the PHP request of its thread, and code still runs
// while that request shuts down: a stream's close here, as an object's free
// handler, a session's save handler or a connection's rollback do. The
// fibers that waited are gone by then, and with them what the thread kept
// on their stacks: such code finds the thread in order, does what it does to
// its end, and the server goes on with a new thread.
func TestCodeThatRunsAsAFatalErrorShutsARequestDown(t *testing.T) {
	// Takes connections and never answers: a read, a connect or a goodbye
	// waits there for good.
	quiet := serveConns(t, func(c *net.TCPConn) { _, _ = io.Copy(io.Discard, c) })
	cases := []struct {
		name    string
		wait    string // what the requests before the fatal error wait in
		waiters int
		do      string // what the close of the kept stream does
		did     string
		needs   func(t *testing.T) []string
	}{
		{"writes to a persistent stream that a request read from", "/wait/stream", 1, "write", "wrote 5", nil},
		{"cancels a context that a request slept under", "/wait/context", 1, "cancel", "canceled", nil},
		{"sends to a channel that a request waited on", "/wait/channel", 1, "send", "sent", nil},
		{"sends to a channel that a request waited on in a select()", "/wait/select", 1, "send", "sent", nil},
		{"unlocks a mutex that a request waited for", "/wait/mutex", 1, "unlock", "unlocked", nil},
		{"runs a task under a context of a request that left last errors", "/wait/context?error=1", 1, "run", "began with NULL 0", nil},
		{"makes a persistent connection while another was being made", "/wait/connect", 1, "connect", "sqlite gave 42", needsPDO},
		{"reads a file in a task while objects waited in their free handler", "/wait/free", 2, "task", "task read 5", waitsExtension},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var env []string
			if c.needs != nil {
				env = c.needs(t)
			}
			note := filepath.Join(t.TempDir(), "note")
			s := serveOnOneThread(t, "testdata/fatal-shutdown/server.php", append(env, "NOTE_FILE="+note)...)
			base := "http://" + s.addr
			var waiters sync.WaitGroup
			defer waiters.Wait()
			sep := "?"
			if strings.Contains(c.wait, "?") {
				sep = "&"
			}
			for range c.waiters {
				waiters.Add(1)
				go func() {
					defer waiters.Done()
					if resp, err := http.Get(base + c.wait + sep + "addr=" + quiet); err == nil {
						resp.Body.Close() // a 500: its thread ended
					}
				}()
			}
			if err := waitForAnswer(base+"/waiting", fmt.Sprint(c.waiters), 10*time.Second); err != nil {
				t.Fatalf("the requests are not in their wait: %v\n%s", err, s.logs.String())
			}
			if resp, err := http.Get(base + "/fatal?do=" + c.do); err == nil {
				resp.Body.Close()
			}
			want := c.did + "\ndone\n"
			if got := fileWithin(note, want, 10*time.Second); got != want {
				t.Fatalf("the close of the kept stream noted %q, want %q\n%s", got, want, s.logs.String())
			}
			if err := waitForAnswer(base+"/ok", "ok\n", 10*time.Second); err != nil {
				t.Errorf("the server after the fatal error: %v\n%s", err, s.logs.String())
			}
		})
	}
}

// A fatal error can end a wait itself: the tables that note the wait find no
// memory. PHP then frees the stack of that fiber at once, and code of the
// app still runs before the request shuts down, its shutdown functions. What
// the wait had noted on the thread went with it: such a function does what
// it does to its end, and the server goes on with a new thread.
func TestAShutdownFunctionAfterAFatalErrorThatEndedAWait(t *testing.T) {
	needsNative(t) // probe.fail_park
	quiet := serveConns(t, func(c *net.TCPConn) { _, _ = io.Copy(io.Discard, c) })
	cases := []struct {
		name   string
		fail   string // the wait that the fatal error ends
		beside bool   // another request waits on a socket all along
		did    string
		needs  func(t *testing.T) []string
	}{
		{"writes to the persistent stream that was read", "/fail/stream", false, "wrote 5", nil},
		{"closes a socket in a fiber after a socket's wait", "/fail/socket", false, "closed true", nil},
		{"makes a persistent connection after another's connect", "/fail/connect", false, "sqlite gave 42", needsPDO},
		{"reads a file in a fiber after a free handler's wait", "/fail/free", false, "read 5", waitsExtension},
		{"closes a socket after a library's wait, beside a request that waits", "/fail/library", true, "closed true", waitsExtension},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var env []string
			if c.needs != nil {
				env = c.needs(t)
			}
			note := filepath.Join(t.TempDir(), "note")
			s := serveOnOneThread(t, "testdata/fatal-shutdown/inside.php", append(env, "NOTE_FILE="+note)...)
			base := "http://" + s.addr
			var beside sync.WaitGroup
			defer beside.Wait()
			if c.beside {
				beside.Add(1)
				go func() {
					defer beside.Done()
					if resp, err := http.Get(base + "/wait?addr=" + quiet); err == nil {
						resp.Body.Close() // a 500: its thread ended
					}
				}()
				if err := waitForAnswer(base+"/waiting", "1", 10*time.Second); err != nil {
					t.Fatalf("the request beside is not in its wait: %v\n%s", err, s.logs.String())
				}
			}
			if resp, err := http.Get(base + c.fail + "?addr=" + quiet); err == nil {
				resp.Body.Close()
			}
			want := c.did + "\ndone\n"
			if got := fileWithin(note, want, 10*time.Second); got != want {
				t.Fatalf("the shutdown function noted %q, want %q\n%s", got, want, s.logs.String())
			}
			if err := waitForAnswer(base+"/ok", "ok\n", 10*time.Second); err != nil {
				t.Errorf("the server after the fatal error: %v\n%s", err, s.logs.String())
			}
		})
	}
}

// needsPDO skips a test where the binary has no PDO driver for MySQL or for
// SQLite.
func needsPDO(t *testing.T) []string {
	t.Helper()
	has := `exit(extension_loaded("pdo_mysql") && extension_loaded("pdo_sqlite") ? 0 : 1);`
	if err := exec.Command(cairoBin, "php", "-r", has).Run(); err != nil {
		t.Skip("the binary under test has no pdo_mysql or no pdo_sqlite")
	}
	return nil
}

// fileWithin returns what the file at path holds once that is want, or what
// it holds when the time is up.
func fileWithin(path, want string, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	for {
		got, _ := os.ReadFile(path)
		if string(got) == want || time.Now().After(deadline) {
			return string(got)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

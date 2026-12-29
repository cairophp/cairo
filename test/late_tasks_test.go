package test

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// lateServer serves testdata/late-tasks on one PHP thread, in a process that
// the test stops.
type lateServer struct {
	nonblockingServer
	t   *testing.T
	cmd *exec.Cmd
}

func startLate(t *testing.T, mode, maxRequests, grace string) lateServer {
	t.Helper()
	s := lateServer{nonblockingServer{addr: freeAddr(), logs: &syncBuffer{}}, t, nil}
	s.cmd = exec.Command(cairoBin, "serve", "testdata/late-tasks/server.php", "--offload-threads", "1", "--grace", grace)
	s.cmd.Env = append(os.Environ(), "CAIRO_HTTP="+s.addr, "LATE_MODE="+mode, "LATE_MAX_REQUESTS="+maxRequests)
	s.cmd.Stdout, s.cmd.Stderr = os.Stderr, s.logs
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s.cmd.ProcessState == nil {
			_ = s.cmd.Process.Kill()
			_ = s.cmd.Wait()
		}
	})
	if err := waitFor(s.addr, 10*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, s.logs.String())
	}
	return s
}

// ask gets path, whose answer does not wait for the task it starts.
func (s lateServer) ask(path string) {
	s.t.Helper()
	if body, err := s.fetch(path); err != nil || body != "answered" {
		s.t.Fatalf("GET %s: %q, %v", path, body, err)
	}
	s.logged("the task began")
}

// logged waits for line in the log.
func (s lateServer) logged(line string) {
	s.t.Helper()
	for end := time.Now().Add(10 * time.Second); !strings.Contains(s.logs.String(), line); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			s.t.Fatalf("no %q in the log:\n%s", line, s.logs.String())
		}
	}
}

// stop has the server stop and returns how long that took.
func (s lateServer) stop() time.Duration {
	s.t.Helper()
	began := time.Now()
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		s.t.Fatal(err)
	}
	if err := s.cmd.Wait(); err != nil {
		s.t.Errorf("the server ended with %v\n%s", err, s.logs.String())
	}
	return time.Since(began)
}

func (s lateServer) ran() bool { return strings.Contains(s.logs.String(), "all of it ran") }

// A task under withoutCancel() goes on after its request, and the PHP thread
// it runs on may have to end before the task has: it ends after it, whatever
// the task waits for, on the thread (a sleep) or through it (a pipe).
func TestAStopWaitsForATaskUnderWithoutCancel(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		for _, wait := range []string{"sleep", "steps", "pipe"} {
			t.Run(mode+"/"+wait, func(t *testing.T) {
				t.Parallel()
				s := startLate(t, mode, "0", "20s")
				s.ask("/task/" + wait)
				if took := s.stop(); !s.ran() || took > 10*time.Second {
					t.Errorf("the task's end was cut, or the stop took too long (%s)\n%s", took, s.logs.String())
				}
			})
		}
	}
}

// A thread that is replaced at its limit of requests ends in a server that
// goes on. In classic mode PHP's request ends after every request.
func TestAReplacedThreadFinishesATaskUnderWithoutCancel(t *testing.T) {
	for mode, maxRequests := range map[string]string{"fibers": "2", "isolated": "2", "classic": "0"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			s := startLate(t, mode, maxRequests, "20s")
			s.ask("/task/sleep")
			for i := 0; i < 3; i++ {
				if _, err := s.fetch("/"); err != nil {
					t.Fatal(err)
				}
			}
			s.logged("all of it ran")
			s.stop()
		})
	}
}

// A reload replaces every thread.
func TestAReloadFinishesATaskUnderWithoutCancel(t *testing.T) {
	t.Parallel()
	s := startLate(t, "fibers", "0", "20s")
	s.ask("/task/sleep")
	if err := s.cmd.Process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	s.logged("php code reloaded")
	s.logged("all of it ran")
	s.stop()
}

// What may go on for longer does not hold a stop: a task past the grace
// time, and one of Context::background(), which belongs to no request.
func TestAStopDoesNotWaitForATaskWithNoEnd(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		for path, grace := range map[string]string{"/task/long": "1s", "/endless": "20s"} {
			t.Run(mode+path, func(t *testing.T) {
				t.Parallel()
				s := startLate(t, mode, "0", grace)
				s.ask(path)
				if took := s.stop(); s.ran() || took > 8*time.Second {
					t.Errorf("the stop took %s\n%s", took, s.logs.String())
				}
			})
		}
	}
}

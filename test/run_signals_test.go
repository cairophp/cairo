package test

import (
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// signalledProgram is the program of testdata/run/signals.php with a request in
// flight, whose answer comes on the channel.
func signalledProgram(t *testing.T, threads, do, when string) (*program, <-chan string) {
	t.Helper()
	p := serveProgram(t, "", []string{"--threads", threads, "testdata/run/signals.php"}, "DO="+do, "WHEN="+when)
	time.Sleep(300 * time.Millisecond) // its task has done what it does with the signal
	slow := make(chan string, 1)
	go func() {
		res, err := http.Get("http://" + p.addr + "/slow")
		if err != nil {
			slow <- err.Error()
			return
		}
		res.Body.Close()
		slow <- res.Status
	}()
	time.Sleep(200 * time.Millisecond) // the request is under way
	return p, slow
}

// SIGTERM ends a program as Cairo does it, with the request in flight
// answered and the code after serve() run, where the program has no handler
// for it or has given the signal back, whenever it did.
func TestRunSignalsGivenBack(t *testing.T) {
	cases := []struct{ do, out string }{
		{"nothing", "after serve()\n"},
		{"default", "after serve()\n"},
		{"given back", "after serve()\n"},
		{"raised again", "handled SIGTERM\nafter serve()\n"},
	}
	for _, c := range cases {
		for _, when := range []string{"before", "while it serves"} {
			for _, threads := range []string{"1", "2"} {
				t.Run(c.do+", "+when+", threads "+threads, func(t *testing.T) {
					t.Parallel()
					p, slow := signalledProgram(t, threads, c.do, when)
					status := p.stop()
					if answer := <-slow; answer != "200 OK" {
						t.Errorf("the request in flight got %q", answer)
					}
					p.ended(status, 0, c.out)
				})
			}
		}
	}
}

// A signal can land on any thread of the process, the program's own too.
func TestRunSignalOnTheProgramsThread(t *testing.T) {
	p, slow := signalledProgram(t, "2", "default", "before")
	tid, err := strconv.Atoi(p.get("/thread"))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Tgkill(p.cmd.Process.Pid, tid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	status := p.end()
	if answer := <-slow; answer != "200 OK" {
		t.Errorf("the request in flight got %q", answer)
	}
	p.ended(status, 0, "after serve()\n")
}

// A signal that the program handles is the program's alone: Cairo neither
// stops for its SIGTERM nor starts it anew for its SIGUSR1.
func TestRunSignalsHandled(t *testing.T) {
	for _, when := range []string{"before", "while it serves"} {
		for _, threads := range []string{"1", "2"} {
			t.Run(when+", threads "+threads, func(t *testing.T) {
				t.Parallel()
				p, slow := signalledProgram(t, threads, "handled", when)
				for _, s := range []syscall.Signal{syscall.SIGTERM, syscall.SIGUSR1} {
					if err := p.cmd.Process.Signal(s); err != nil {
						t.Fatal(err)
					}
					time.Sleep(300 * time.Millisecond)
				}
				if answer := <-slow; answer != "200 OK" {
					t.Errorf("the request in flight got %q", answer)
				}
				p.get("/")
				if err := p.cmd.Process.Signal(syscall.SIGINT); err != nil {
					t.Fatal(err)
				}
				p.ended(p.end(), 0, "handled SIGTERM\nhandled SIGUSR1\nafter serve()\n")
				if logs := p.logs.String(); strings.Contains(logs, "restarting") {
					t.Errorf("Cairo took the program's SIGUSR1:\n%s", logs)
				}
			})
		}
	}
}

// `cairo admin stop` is a SIGTERM, for the program too.
func TestRunSignalFromTheAdminSocket(t *testing.T) {
	for _, c := range []struct{ do, out string }{{"handled", "handled SIGTERM\nafter serve()\n"}, {"nothing", "after serve()\n"}} {
		t.Run(c.do, func(t *testing.T) {
			socket := adminSocket(t)
			p := serveProgram(t, "", []string{"--threads", "2", "--admin-socket", socket, "testdata/run/signals.php"}, "DO="+c.do, "WHEN=before")
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if c, err := net.Dial("unix", socket); err == nil {
					c.Close()
					break
				} else if time.Now().After(deadline) {
					t.Fatal(err)
				}
			}
			if out, err := exec.Command(cairoBin, "admin", "--socket", socket, "stop").CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if c.do == "handled" {
				time.Sleep(300 * time.Millisecond)
				p.get("/") // its handler ends nothing
				if err := p.cmd.Process.Signal(syscall.SIGINT); err != nil {
					t.Fatal(err)
				}
			}
			p.ended(p.end(), 0, c.out)
		})
	}
}

// A signal that the program ignores does nothing.
func TestRunSignalsIgnored(t *testing.T) {
	p, slow := signalledProgram(t, "2", "ignored", "while it serves")
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if answer := <-slow; answer != "200 OK" {
		t.Errorf("the request in flight got %q", answer)
	}
	p.get("/")
	if err := p.cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	p.ended(p.end(), 0, "after serve()\n")
}

// The signals are the program's: a request that another thread answers can
// set no handler, and is told so.
func TestRunSignalsInARequest(t *testing.T) {
	p := serveProgram(t, "", []string{"--threads", "2", "testdata/run/signals.php"}, "DO=nothing")
	if got := p.get("/in-a-request"); !strings.HasPrefix(got, "pcntl_signal() is for the program: ") {
		t.Errorf("got %q", got)
	}
	p.ended(p.stop(), 0, "after serve()\n")
}

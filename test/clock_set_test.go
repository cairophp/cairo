package test

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// clockSet returns the environment of a server whose PHP and C read a time
// of day that is ahead of the system's (testdata/clock-set/clock.c), by
// what the file that CAIRO_TEST_CLOCK names says, while its Go reads the
// system's: what the two see of each other's times when the system's clock
// is set, which no test can do. The test is skipped where that cannot be:
// no C compiler, or a binary that takes its clock from no library a test
// can stand before (the static one).
func clockSet(t *testing.T, ahead time.Duration) []string {
	t.Helper()
	if sanitized(t) {
		t.Skip("a build under the address sanitizer takes no library before its own")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no C compiler to build the clock of the test")
	}
	dir := t.TempDir()
	lib := filepath.Join(dir, "clock.so")
	if out, err := exec.Command(cc, "-shared", "-fPIC", "-O2", "-o", lib, "testdata/clock-set/clock.c", "-ldl").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	env := func(name string, ahead time.Duration) []string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, binary.NativeEndian.AppendUint64(nil, uint64(ahead)), 0o600); err != nil {
			t.Fatal(err)
		}
		return []string{"LD_PRELOAD=" + lib, "CAIRO_TEST_CLOCK=" + file}
	}
	const probe = time.Hour
	php := exec.Command(cairoBin, "php", "-r", "echo time();")
	php.Env = append(os.Environ(), env("probe", probe)...)
	out, err := php.Output()
	if err != nil {
		t.Fatalf("cairo php under the clock of the test: %v", err)
	}
	now, err := strconv.ParseInt(string(out), 10, 64)
	if err != nil {
		t.Fatalf("time(): %q", out)
	}
	if off := time.Unix(now, 0).Sub(time.Now()); off < probe/2 {
		t.Skip("the binary under test reads its clock through no library that the test can stand before")
	}
	return env("clock", ahead)
}

// The system's clock is set while a server runs: a virtual machine that
// was paused has its clock put right by its agent, a laptop wakes, an admin
// or a time daemon steps it. A deadline is a time on the clock that nobody
// sets, for Go and for PHP, so a request has the time it was given whatever
// the time of day does: the thirty seconds of the server's timeout, and the
// five of a context that PHP made under it, for a wait on the thread and
// for an operation in Go. Told as a time of day that each side read its
// clock again for, a clock set forward by more than the timeout had ended
// every request in flight and every one that waited for a thread (#288),
// and one set back gave them that much more time. The server's PHP reads a
// time of day here that is ahead of its Go's, or behind it: what each side
// sees of a time that the other wrote before the clock was set.
func TestDeadlinesWhenTheClockIsSet(t *testing.T) {
	s := serveOnOneThread(t, "testdata/clock-set/server.php", clockSet(t, 0)...)
	for _, c := range []struct{ name, before, path string }{
		{"forward, before the request began", "35", "/left"},
		{"back, before the request began", "-35", "/left"},
		{"forward, while the request runs", "0", "/left?set=35"},
		{"back, while the request runs", "0", "/left?set=-35"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := s.fetch("/clock?ahead=" + c.before); err != nil {
				t.Fatal(err)
			}
			raw, err := s.fetch(c.path)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Request, Five string
				Left          float64
				FiveLeft      float64 `json:"five_left"`
				EndsIn        float64 `json:"ends_in"`
			}
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatalf("%s: %v", raw, err)
			}
			if got.Request != "ok" || got.Left <= 25 || got.Left > 30 {
				t.Errorf("under the server's timeout of 30 s: %s", raw)
			}
			if got.Five != "ok" || got.FiveLeft <= 3 || got.FiveLeft > 5 {
				t.Errorf("under a context of 5 s: %s", raw)
			}
			// Context::deadline() is a time of day: the one that the clock
			// has now for the end.
			if math.Abs(got.EndsIn-got.Left) > 1 {
				t.Errorf("the deadline is %.1f s away by the time of day, and %.1f s are left: %s", got.EndsIn, got.Left, raw)
			}
		})
	}
}

// Since when a PHP thread runs is a time on that clock too. Its thread
// writes it and Go reads it: with the time of day for it, a thread that
// ran PHP while the clock was set forward had run for as long as the clock
// was set by, which the blocking detector reported and dispatch took for a
// thread that is stuck, and with the clock set back it ran since a time to
// come, so a thread that was kept was not reported and dispatch took it
// for one that would be back at once. The server's PHP and C are that much
// ahead of its Go here for as long as the test says, where a clock that is
// set is so for the stretch of PHP that it was set in.
func TestBusyThreadsWhenTheClockIsSet(t *testing.T) {
	s := serveOnOneThread(t, "testdata/clock-set/server.php", clockSet(t, 0)...)
	reports := func() int { return strings.Count(s.logs.String(), "cairo: blocking") }
	fetch := func(path string) {
		t.Helper()
		if _, err := s.fetch(path); err != nil {
			t.Fatal(err)
		}
	}

	// The thread's time of day is ahead of Go's: the clock was set back.
	fetch("/clock?ahead=35")
	fetch("/keep?for=0.5")
	for deadline := time.Now().Add(2 * time.Second); reports() == 0 && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	if n := reports(); n != 1 {
		t.Fatalf("a request kept its thread for 0.5 s, with a threshold of 0.2 s: %d blocking reports, want 1:\n%s", n, s.logs.String())
	}

	// And behind it: the clock was set forward. Under the threshold, and
	// long enough for the detector to look at the thread while each runs.
	fetch("/clock?ahead=-35")
	for range 8 {
		fetch("/keep?for=0.1")
	}
	time.Sleep(300 * time.Millisecond)
	if n := reports(); n != 1 {
		t.Fatalf("requests that kept their thread for 0.1 s were reported, %d reports in all:\n%s", n, s.logs.String())
	}
}

// A pool counts how old a connection is to retire it before its server
// cuts it. By the time of day alone, a clock that was set back kept a
// connection for that much longer than the pool was told; by the clock that
// nobody sets alone, the time a machine was suspended would not count. The
// older of the two counts: a connection idle for 0.3 s of a limit of 0.2 s
// goes although the clock went back 35 s meanwhile, and one goes at once
// when the clock is set forward by more than the limit.
func TestAPoolsAgesWhenTheClockIsSet(t *testing.T) {
	s := serveOnOneThread(t, "testdata/clock-set/server.php", clockSet(t, 0)...)
	got, err := s.fetch("/pool")
	if err != nil {
		t.Fatal(err)
	}
	if got != "[1,2,3]" {
		t.Errorf("the connections taken, each after the one before was idle past the limit: %s, want [1,2,3]", got)
	}
}

// A script that C serves has its deadline on the stack of its thread,
// which C made of the same time of day: with the clock set forward its
// request was over as it began, and with the clock set back a script that
// waits past the server's timeout was not stopped.
func TestAScriptsDeadlineWhenTheClockIsSet(t *testing.T) {
	site := t.TempDir()
	script := "<?php usleep((int) ($_GET['ms'] ?? 0) * 1000); echo 'done';"
	if err := os.WriteFile(filepath.Join(site, "index.php"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		ahead  time.Duration
		path   string
		status int
	}{
		{"forward", 35 * time.Second, "/index.php?ms=100", 200},
		{"back", -35 * time.Second, "/index.php?ms=3000", 504},
	} {
		t.Run(c.name, func(t *testing.T) {
			addr := freeAddr()
			base := startScripts(t, addr, []string{site, "--listen", addr, "--threads", "1", "--offload-threads", "1", "--timeout", "1s"}, clockSet(t, c.ahead))
			start := time.Now()
			status, raw := body(t, base+c.path)
			if took := time.Since(start); status != c.status || took > 2*time.Second {
				t.Errorf("GET %s with a timeout of 1 s: %d after %s, want %d: %s", c.path, status, took, c.status, raw)
			}
			// The script was stopped at its deadline: its thread is free.
			start = time.Now()
			if status, raw := body(t, base+"/index.php"); status != 200 || time.Since(start) > time.Second {
				t.Errorf("the request after it: %d after %s: %s", status, time.Since(start), raw)
			}
		})
	}
}

// A Rust function reads its context's end as a time of day, which is what
// Rust's own clock tells: it is told the time of day that the clock has for
// that end when it asks, so what is left is right whatever the clock was
// set to since the call began.
func TestARustFunctionsDeadlineWhenTheClockIsSet(t *testing.T) {
	needsRust(t)
	for _, ahead := range []time.Duration{35 * time.Second, -35 * time.Second} {
		t.Run(ahead.String(), func(t *testing.T) {
			addr := freeAddr()
			base := startScripts(t, addr, []string{"testdata/native-rust/server.php", "--threads", "1", "--offload-threads", "1"},
				append(clockSet(t, ahead), "CAIRO_HTTP="+addr, "CAIRO_TIMEOUT=5"))
			_, raw := body(t, base+"/contexts")
			type seen struct {
				Deadline  bool
				Remaining *int `json:"remaining_ms"`
			}
			var got struct{ Request, Shorter seen }
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("%s: %v", raw, err)
			}
			if r := got.Request; !r.Deadline || r.Remaining == nil || *r.Remaining < 3000 || *r.Remaining > 5000 {
				t.Errorf("under the request's deadline of 5 s: %s", raw)
			}
			if s := got.Shorter; !s.Deadline || s.Remaining == nil || *s.Remaining < 100 || *s.Remaining > 500 {
				t.Errorf("under a context of 0.5 s: %s", raw)
			}
		})
	}
}

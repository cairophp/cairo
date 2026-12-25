package test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// PHP's sleep(), usleep() and time_nanosleep() with a time that PHP converts
// to the integer they take (a float, a numeric string), from a file that
// declares no strict types: 20 requests that each sleep so on ONE PHP thread
// sleep side by side, as with an integer. One after another they would take
// 8 s, and 20 s for sleep().
func TestASleepWithAConvertedTimeSuspendsItsFiber(t *testing.T) {
	s := serveOnOneThread(t, "testdata/sleep-hooks/server.php")
	for _, as := range []string{"int", "float", "string", "nanosleep", "sleep"} {
		t.Run(as, func(t *testing.T) {
			took, err := s.together(20, "/wait?as="+as, "ok")
			if err != nil {
				t.Fatal(err)
			}
			if took > 3*time.Second {
				t.Fatalf("20 requests took %v: the sleeps held the thread", took.Round(time.Millisecond))
			}
		})
	}
}

// A time that PHP refuses is PHP's to refuse: a file that declares strict
// types gets PHP's own TypeError for a float.
func TestASleepInAStrictFileTakesAnIntegerOnly(t *testing.T) {
	s := serveOnOneThread(t, "testdata/sleep-hooks/server.php")
	body, err := s.fetch("/strict")
	if err != nil {
		t.Fatal(err)
	}
	if want := "usleep(): Argument #1 ($microseconds) must be of type int, float given\n"; body != want {
		t.Fatalf("/strict: %q, want %q", body, want)
	}
}

// What PHP says as it converts a time is said once: where the fiber is
// suspended for the sleep, and where PHP's own function sleeps after the
// hook has read the time (classic mode, on the thread's own stack).
func TestASleepsConversionIsToldOnce(t *testing.T) {
	cases := []struct {
		as   string
		said []string
	}{
		{"int", []string{}},
		{"fraction", []string{"Implicit conversion from float 1000.5 to int loses precision"}},
		{"null", []string{"usleep(): Passing null to parameter #1 ($microseconds) of type int is deprecated"}},
		{"float-string", []string{`Implicit conversion from float-string "0.5" to int loses precision`}},
	}
	for _, mode := range []string{"fiber", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/sleep-hooks/server.php", "CAIRO_CONCURRENCY="+mode)
			for _, c := range cases {
				body, err := s.fetch("/notices?as=" + c.as)
				if err != nil {
					t.Fatal(err)
				}
				var said []string
				decode(t, body, &said)
				if !slices.Equal(said, c.said) {
					t.Errorf("%s: PHP said %q, want %q", c.as, said, c.said)
				}
			}
		})
	}
}

// The time that a sleep was called with is its caller's variable, which is
// as it was after the sleep, whoever slept.
func TestASleepLeavesItsCallersVariableAsItWas(t *testing.T) {
	for _, mode := range []string{"fiber", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/sleep-hooks/server.php", "CAIRO_CONCURRENCY="+mode)
			body, err := s.fetch("/kept?for=1000")
			if err != nil {
				t.Fatal(err)
			}
			if want := "string 1000\n"; body != want {
				t.Fatalf("/kept: %q, want %q", body, want)
			}
		})
	}
}

// A sleep whose time PHP converted ends at the request's deadline as one of
// an integer does, and its thread is free for the next request: in a fiber,
// and on the thread's own stack in classic mode.
func TestAConvertedSleepEndsAtTheDeadline(t *testing.T) {
	for _, mode := range []string{"fiber", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/sleep-hooks/server.php", "CAIRO_CONCURRENCY="+mode, "CAIRO_TIMEOUT=0.5")
			begin := time.Now()
			resp, err := http.Get("http://" + s.addr + "/wait?as=long")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusGatewayTimeout || time.Since(begin) > 2*time.Second {
				t.Fatalf("a sleep of 3 s: %d after %v, want 504 at the deadline of 0.5 s", resp.StatusCode, time.Since(begin).Round(time.Millisecond))
			}
			begin = time.Now()
			body, err := s.fetch("/ok")
			if err != nil {
				t.Fatal(err)
			}
			if took := time.Since(begin); strings.TrimSpace(body) != "ok" || took > time.Second {
				t.Fatalf("the next request: %q after %v: the sleep held the thread past the deadline", body, took.Round(time.Millisecond))
			}
		})
	}
}

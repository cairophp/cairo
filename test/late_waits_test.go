package test

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var lateWaits = []string{"recv", "send", "sleep", "select", "lock"}

// A wait asks whether its context's deadline is past with the reading of
// the clock that its thread took when the fiber got the thread (under.c),
// so a fiber that computed past its deadline begins its wait. The wait's
// timer is due, and the loop's next turn ends it with the deadline's
// exception: in a script, and in a request, with time slices, which give the
// fiber a newer reading, and without.
func TestAWaitBegunPastItsDeadlineEndsAtOnce(t *testing.T) {
	var want strings.Builder
	for _, in := range lateWaits {
		fmt.Fprintf(&want, "%s: Cairo\\Context\\DeadlineExceeded at once\n", in)
	}
	want.WriteString("mixed: as it should be\nstill parked: 0\n")
	got := runCLI(t, cliRun{args: []string{"php", "testdata/late-waits/script.php"}})
	if got.status != 0 || got.stdout != want.String() {
		t.Errorf("status %d, stderr %q, stdout:\n%s\nwant:\n%s", got.status, got.stderr, got.stdout, want.String())
	}
	for _, slices := range []string{"5ms", "0"} {
		s := serveOnOneThread(t, "testdata/late-waits/server.php", "CAIRO_TIME_SLICE="+slices)
		for _, in := range lateWaits {
			got, err := s.fetch("/late?in=" + in)
			if err != nil {
				t.Fatal(err)
			}
			if want := `Cairo\Context\DeadlineExceeded at once`; got != want {
				t.Errorf("time slices of %s, a %s past its deadline: %q, want %q", slices, in, got, want)
			}
		}
		s.wantParked(t, "0")
	}
}

// wantParked asks how many fibers the server's one thread has parked.
func (s nonblockingServer) wantParked(t *testing.T, want string) {
	t.Helper()
	got, err := s.fetch("/parked")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("%s fibers are parked, want %s", got, want)
	}
}

// A thread keeps the list of a request's waits for the request's next wait
// and drops the lists of requests that wait no more once they are most of
// its lists (parked.c): 300 requests that each sleep once, one after
// another, leave nothing that the next ones trip over, and 50 that sleep
// 300 ms at the same time on the ONE thread still take 300 ms together.
func TestRequestsThatWaitOneAfterAnother(t *testing.T) {
	s := serveOnOneThread(t, "testdata/late-waits/server.php")
	for i := 0; i < 300; i++ {
		if got, err := s.fetch("/nap?ms=1"); err != nil || got != "slept" {
			t.Fatalf("request %d: %q, %v", i, got, err)
		}
	}
	took, err := s.together(50, "/nap?ms=300", "slept")
	if err != nil {
		t.Fatal(err)
	}
	if took > 2*time.Second {
		t.Errorf("50 requests that sleep 300 ms took %v on one thread: they waited for each other", took)
	}
	s.wantParked(t, "0")
}

// The timer of a wait that ended early goes with it when it is the last of
// the heap's list (parked.c), which leaves the heap one: sleepers of 1 to 20
// ms wake after their time and in the order their times were up while two
// tasks pass a number back and forth 2,000 times under the same deadline,
// each pass a wait that another fiber ends. With no time slices, whose end
// can make a sleeper that woke give way before it says so.
func TestTimersKeepTheirOrderBesideWaitsThatEndEarly(t *testing.T) {
	s := serveOnOneThread(t, "testdata/late-waits/server.php", "CAIRO_TIME_SLICE=0")
	for i := 0; i < 5; i++ {
		got, err := s.fetch("/mixed")
		if err != nil {
			t.Fatal(err)
		}
		if got != "as it should be" {
			t.Errorf("round %d: %s", i, got)
		}
	}
	s.wantParked(t, "0")
}

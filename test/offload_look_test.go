package test

import (
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
)

// offloadLooks asks testdata/offload-look, on one PHP thread with one
// offload thread, for n jobs in a row that each compute for us
// microseconds, and returns what the request thread's looks came to.
func offloadLooks(t *testing.T, n, us int) (leftOut, missed, caught int) {
	t.Helper()
	needsNative(t) // probe.looks
	s := serveOnOneThread(t, "testdata/offload-look/server.php")
	status, got := body(t, fmt.Sprintf("http://%s/jobs?n=%d&us=%d", s.addr, n, us))
	if status != 200 {
		t.Fatalf("%d %s\n%s", status, got, s.logs.String())
	}
	var r struct {
		Sum     int
		LeftOut int `json:"left_out"`
		Missed  int
		Caught  int
	}
	if err := json.Unmarshal(got, &r); err != nil {
		t.Fatalf("%v in %s", err, got)
	}
	if want := n * (n + 1) / 2; r.Sum != want {
		t.Errorf("the results of %d jobs add up to %d, want %d", n, r.Sum, want)
	}
	return r.LeftOut, r.Missed, r.Caught
}

// A thread that sent an offload job looks for its result before it sleeps.
// A job that computes for 2 ms never answers within the look, so the looks
// that caught nothing leave the next ones out, one, two, up to 16: of 40
// such jobs the thread looks for 6, where a look for each would burn its
// length before every sleep.
func TestLooksForLongOffloadJobsAreLeftOut(t *testing.T) {
	const n = 40
	leftOut, missed, caught := offloadLooks(t, n, 2000)
	if runtime.NumCPU() < 2 {
		if leftOut+missed+caught != 0 {
			t.Errorf("a machine of one CPU looked: %d left out, %d missed, %d caught", leftOut, missed, caught)
		}
		return
	}
	if leftOut+missed+caught > n {
		t.Errorf("%d left out + %d missed + %d caught, want one of them at most for each of %d jobs", leftOut, missed, caught, n)
	}
	// 34 when no look caught anything; a look whose thread lost its CPU
	// for 2 ms finds the result and has the next job looked for.
	if leftOut < n/2 {
		t.Errorf("%d of %d looks were left out (%d missed, %d caught), want most of them", leftOut, n, missed, caught)
	}
}

// Short jobs in a row are what the look is for: where the machine has the
// result back within the look, the look catches it and the next job is
// looked for too. How many are caught is the machine's (a debug build under
// a sanitizer catches none), so what holds everywhere is the bound: a look
// that caught nothing leaves 16 out at most, so the thread goes on looking
// for one hand-over in 17 at least, and finds out when the jobs got short.
// A result that came before the thread was back at its loop needs no look,
// so the three add up to no more than the jobs.
func TestLooksForOffloadJobsAreTriedAgain(t *testing.T) {
	const n = 2000
	leftOut, missed, caught := offloadLooks(t, n, 0)
	if runtime.NumCPU() < 2 {
		return
	}
	if leftOut+missed+caught > n {
		t.Errorf("%d left out + %d missed + %d caught, want one of them at most for each of %d jobs", leftOut, missed, caught, n)
	}
	if leftOut > 16*(missed+1) {
		t.Errorf("%d looks were left out for %d that caught nothing, want 16 at most for each", leftOut, missed)
	}
	if missed+caught == 0 {
		t.Errorf("no look for %d jobs (%d left out)", n, leftOut)
	}
	t.Logf("%d jobs: %d looks caught the result, %d caught nothing, %d were left out", n, caught, missed, leftOut)
}

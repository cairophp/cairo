package test

import (
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"
)

// A thread keeps the fibers that its load used and gives them back after
// it: 300 requests that wait at once on one thread leave their fibers idle
// for the next ones, and a few seconds later most of their stacks are
// unmapped again. The thread then serves as many once more.
func TestIdleFibersFollowTheLoad(t *testing.T) {
	fetch := startSupervise(t)
	mappings := func() int {
		_, body := fetch("/mappings")
		n, err := strconv.Atoi(body)
		if err != nil {
			t.Fatalf("/mappings: %q", body)
		}
		return n
	}
	before := mappings()
	if before == 0 {
		t.Skip("no /proc/self/maps to count the mappings in")
	}
	const waiting = 300
	burst := func() {
		var wg sync.WaitGroup
		for range waiting {
			wg.Go(func() {
				if code, _ := fetch("/slow"); code != http.StatusOK {
					t.Errorf("/slow: status %d", code)
				}
			})
		}
		wg.Wait()
	}

	burst()
	// A fiber is two mappings, its stack and the guard page below it.
	if kept := mappings(); kept < before+waiting {
		t.Fatalf("%d memory mappings after %d requests waited at once, %d before: their fibers were not kept", kept, waiting, before)
	}
	deadline := time.Now().Add(30 * time.Second)
	for mappings() > before+waiting/2 {
		if time.Now().After(deadline) {
			t.Fatalf("%d memory mappings 30s after the load, %d before it: the idle fibers were not given back", mappings(), before)
		}
		time.Sleep(100 * time.Millisecond)
	}
	burst()
}

// In classic mode the idle fibers are their PHP request's: a request that
// ran a hundred tasks at once leaves the thread's next request none, and
// that one runs as many.
func TestClassicRequestLeavesNoIdleFibers(t *testing.T) {
	eachClassic(t, 1, func(t *testing.T, base string) {
		for range 5 {
			if _, body := classicGet(t, http.DefaultClient, base+"/many.php"); body != "4950\n" {
				t.Fatalf("many.php: %q", body)
			}
		}
	})
}

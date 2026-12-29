package sapi

import (
	"slices"
	"sync"
	"testing"
)

// What an owner still has ends with it, what was released does not, and
// what comes too late ends at once.
func TestWhatAnOwnerHasEndsWithIt(t *testing.T) {
	var mu sync.Mutex
	var ended []string
	var all sync.WaitGroup
	open := func(id uint64, name string) (func(), bool) {
		return own(id, func() {
			mu.Lock()
			defer mu.Unlock()
			ended = append(ended, name)
			all.Done()
		})
	}
	a, b := uint64(goOwnerBegin()), uint64(goOwnerBegin())
	all.Add(2)
	_, _ = open(a, "kept")
	release, _ := open(a, "closed")
	release()
	_, _ = open(b, "another's")
	endOwner(a)
	if _, ok := open(a, "late"); ok {
		t.Error("something was opened for an owner that is over")
	}
	release()
	all.Wait()
	if slices.Sort(ended); !slices.Equal(ended, []string{"kept", "late"}) {
		t.Errorf("ended: %q", ended)
	}
	all.Add(1)
	endOwner(b)
	all.Wait()
}

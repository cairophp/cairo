package core

import (
	"sync"
	"sync/atomic"
	"testing"
)

// A look that caught nothing leaves the next one out, then two, up to
// lookSkips, and one that caught its answer has the next call look again.
func TestALookThatCaughtNothingLeavesTheNextOnesOut(t *testing.T) {
	var l looks
	if !l.due() {
		t.Fatal("the first call may not look")
	}
	for _, want := range []int{1, 2, 4, 8, 16, 16} {
		l.looked(false)
		out := 0
		for !l.due() {
			out++
		}
		if out != want {
			t.Fatalf("%d looks left out after one that caught nothing, want %d", out, want)
		}
	}
	l.looked(true)
	l.looked(false)
	if l.due() {
		t.Error("the look after one that caught nothing is due, want it left out")
	}
	if !l.due() {
		t.Error("a second look is left out after one that caught and one that did not, want one")
	}
}

// The calls of many goroutines leave out as many looks as one would have:
// a count that two of them read at once is taken once.
func TestLooksLeftOutAreCountedOnce(t *testing.T) {
	var l looks
	l.skip.Store(lookSkips / 2)
	l.looked(false)

	var wg sync.WaitGroup
	left := make(chan struct{}, 8*lookSkips)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < lookSkips; i++ {
				if !l.due() {
					left <- struct{}{}
				}
			}
		}()
	}
	wg.Wait()
	if n := len(left); n != lookSkips {
		t.Errorf("%d looks left out, want %d", n, lookSkips)
	}
}

// A call looks only while no other request thread holds a call, and two
// CPUs are free beside its own thread and the threads that run PHP all the
// same, the offload threads among them.
func TestACallLooksOnlyOnAServerWithNothingElseToDo(t *testing.T) {
	cpus := autoThreads
	t.Cleanup(func() { autoThreads = cpus })

	threads := make([]*thread, 4)
	for i := range threads {
		threads[i] = &thread{id: 20 + i, box: &mailbox{}}
	}
	e := &Engine{workers: make([]atomic.Pointer[thread], 4), offload: make([]atomic.Pointer[thread], 1)}
	for i, th := range threads[:3] {
		e.workers[i].Store(th) // and no thread in slot 3
	}
	e.offload[0].Store(threads[3])
	mine := threads[0]
	mine.inflight.Store(1)
	mine.box.since.Store(1) // whether the call's own thread runs yet changes nothing

	for _, c := range []struct {
		cpus  int
		busy  []int // the threads that run PHP
		calls []int // the threads that hold a call
		want  bool
	}{
		{1, nil, nil, false},
		{2, nil, nil, false},
		{3, nil, nil, true},
		{3, []int{1}, nil, false},
		{4, []int{1}, nil, true},
		{4, []int{1, 2}, nil, false},
		{4, []int{3}, nil, true},
		{4, []int{1, 3}, nil, false},
		{6, []int{1, 2, 3}, nil, true},
		{64, nil, []int{2}, false},
		{64, []int{3}, []int{3}, true}, // an offload thread's jobs are no calls
	} {
		autoThreads = c.cpus
		for _, th := range threads[1:] {
			th.box.since.Store(0)
			th.inflight.Store(0)
		}
		for _, i := range c.busy {
			threads[i].box.since.Store(1)
		}
		for _, i := range c.calls {
			threads[i].inflight.Store(1)
		}
		if got := e.idle(mine); got != c.want {
			t.Errorf("%d CPUs, threads %v run PHP and %v hold a call: a look %v, want %v", c.cpus, c.busy, c.calls, got, c.want)
		}
	}
}

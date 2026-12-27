package test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// handoffServer serves testdata/handoff on one PHP thread; get asks it for a
// path and decodes the JSON it answers into out.
func handoffServer(t *testing.T, env ...string) (s nonblockingServer, get func(path string, out any)) {
	t.Helper()
	needsNative(t) // probe.handoffs
	s = serveOnOneThread(t, "testdata/handoff/server.php", env...)
	return s, func(path string, out any) {
		t.Helper()
		status, got := body(t, "http://"+s.addr+path)
		if status != 200 {
			t.Fatalf("%s: %d %s\n%s", path, status, got, s.logs.String())
		}
		if err := json.Unmarshal(got, out); err != nil {
			t.Fatalf("%s: %v in %s", path, err, got)
		}
	}
}

// A fiber that begins to wait while another is ready switches straight to
// that one: two fibers that pass a number back and forth make one switch
// for each pass, where the way through the thread's loop is two. Every 64th
// goes through the loop, which has Go's events and the timers to look at.
func TestAWaitingFiberHandsItsThreadOn(t *testing.T) {
	_, get := handoffServer(t)
	var got struct{ Sum, Handoffs int }
	const n = 2000
	get(fmt.Sprintf("/trips?n=%d", n), &got)
	if want := n * (n + 1) / 2; got.Sum != want {
		t.Errorf("the sum of what came back is %d, want %d", got.Sum, want)
	}
	if got.Handoffs < 2*n*9/10 || got.Handoffs > 2*n {
		t.Errorf("%d hand-offs for %d round trips, want nearly two each and no more", got.Handoffs, n)
	}
}

// The fibers run in the order they became ready, handed to or not.
func TestHandedFibersRunInTheOrderTheyBecameReady(t *testing.T) {
	_, get := handoffServer(t)
	var got struct {
		Log      []int
		Handoffs int
	}
	get("/order", &got)
	var want []int
	for _, base := range []int{0, 100} {
		for i := 0; i < 10; i++ {
			want = append(want, base+i)
		}
	}
	if fmt.Sprint(got.Log) != fmt.Sprint(want) {
		t.Errorf("the tasks ran in the order %v, want %v", got.Log, want)
	}
	if got.Handoffs == 0 {
		t.Error("no fiber handed its thread on, so the test has shown nothing")
	}
}

// What a request has for itself (a registered static, its environment, its
// last error, the statics of its world) is there after a switch that came
// straight from a fiber of another request, as after one from the loop.
func TestAHandOffBetweenTwoRequestsMovesTheirValues(t *testing.T) {
	for _, world := range []string{"", "&world=1"} {
		_, get := handoffServer(t)
		var wg sync.WaitGroup
		got := make([]struct{ Wrong, Turns, Handoffs int }, 4)
		for i := range got {
			wg.Add(1)
			go func() {
				defer wg.Done()
				get(fmt.Sprintf("/mine?who=request-%d&ms=300%s", i, world), &got[i])
			}()
		}
		wg.Wait()
		handoffs := 0
		for i, r := range got {
			if r.Wrong != 0 || r.Turns == 0 {
				t.Errorf("request %d%s found another's values %d of %d times, want never", i, world, r.Wrong, r.Turns)
			}
			handoffs += r.Handoffs
		}
		if handoffs == 0 {
			t.Errorf("no fiber handed its thread on%s, so the test has shown nothing", world)
		}
	}
}

// A fiber that the app made itself (new Fiber) is bound to no request and
// runs with the values of the code that resumed it, which is the thread's
// loop when Cairo wakes it: a fiber of a request that waits does not hand
// its thread to it, or it would run with that request's.
func TestAFiberOfTheAppsOwnIsNotHandedTo(t *testing.T) {
	_, get := handoffServer(t)
	var got struct {
		Seen, Mine string
		Handoffs   int
	}
	get("/stranger", &got)
	if got.Seen != "nobody" || got.Mine != "the request" {
		t.Errorf("the app's fiber found %q and the request %q, want nobody and the request", got.Seen, got.Mine)
	}
	if got.Handoffs == 0 {
		t.Error("no fiber handed its thread on, so the test has shown nothing")
	}
}

// Fibers that keep waking each other do not keep the thread: the loop still
// takes Go's events and the timers after 64 of them at most, so another
// request is answered and a sleep ends on time meanwhile.
func TestHandOffsLeaveTheLoopItsTurn(t *testing.T) {
	s, get := handoffServer(t)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var got struct{ Trips int }
		get("/busy?ms=1000", &got)
		if got.Trips == 0 {
			t.Error("the busy request made no round trip")
		}
	}()
	time.Sleep(200 * time.Millisecond)
	for i := 0; i < 5; i++ {
		began := time.Now()
		_, slept := body(t, "http://"+s.addr+"/nap?ms=20")
		ms, _ := strconv.Atoi(strings.TrimSpace(string(slept)))
		if took := time.Since(began); ms < 20 || ms > 120 || took > 500*time.Millisecond {
			t.Errorf("a sleep of 20 ms beside fibers that wake each other took %d ms, its request %v", ms, took)
		}
	}
	wg.Wait()
}

// A fatal error in a fiber that was handed to ends the loop that counted
// the hand-offs, and PHP code still runs on the thread, the shutdown
// functions: a fiber that suspends there hands on to no fiber of the request
// that is gone, and the server goes on with a new thread.
func TestAFatalErrorInAHandedFiberEndsTheHandOffs(t *testing.T) {
	note := filepath.Join(t.TempDir(), "note")
	s, _ := handoffServer(t, "NOTE_FILE="+note)
	base := "http://" + s.addr
	if resp, err := http.Get(base + "/fatal"); err == nil {
		resp.Body.Close() // a 500: its thread ended
	}
	want := "no fiber ran\ndone\n"
	if got := fileWithin(note, want, 10*time.Second); got != want {
		t.Fatalf("the shutdown function noted %q, want %q\n%s", got, want, s.logs.String())
	}
	if err := waitForAnswer(base+"/ok", "ok\n", 10*time.Second); err != nil {
		t.Errorf("the server after the fatal error: %v\n%s", err, s.logs.String())
	}
}

package test

import (
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

// startShared serves examples/worlds/shared.php: ONE app that the thread
// booted outside every world and whose objects it keeps (World::keep()),
// and a world for each request in flight.
func startShared(t *testing.T, mode string) string {
	t.Helper()
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "run", "--threads", "1", "../examples/worlds/shared.php")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_MODE="+mode)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return addr
}

// What a request found in the shared app.
type sharedState struct {
	User, First, Route, Visit *string
	Locale, Region, Stage     string
	Handled                   int
}

type sharedVisit struct {
	Seat          int
	Before, After sharedState
}

func (s sharedState) String() string {
	str := func(p *string) string {
		if p == nil {
			return "null"
		}
		return *p
	}
	return fmt.Sprintf("{user=%s first=%s route=%s visit=%s locale=%s region=%s stage=%s handled=%d}",
		str(s.User), str(s.First), str(s.Route), str(s.Visit), s.Locale, s.Region, s.Stage, s.Handled)
}

// booted is the app as server.php left it: where every world starts.
func booted(s sharedState) bool {
	return s.User == nil && s.First == nil && s.Route == nil && s.Visit == nil &&
		s.Locale == "en" && s.Region == "eu" && s.Stage == "Booted" && s.Handled == 0
}

// own is the app after the visit of name, in a world whose first visitor
// was first and which has served handled requests.
func own(s sharedState, name, first string, handled int) bool {
	path := "/login/" + name
	return s.User != nil && *s.User == name && s.First != nil && *s.First == first &&
		s.Route != nil && *s.Route == path && s.Visit != nil && *s.Visit == path &&
		s.Locale == name && s.Region == "eu" && s.Stage == "Serving" && s.Handled == handled
}

// 50 requests on ONE PHP thread and ONE booted app each change what the
// app's objects hold (a private property, an inherited array, a property
// that boot left uninitialized, a readonly one, an object made for the
// request), wait 200 ms while the others run, and read it back from an
// async() task. Each must find the app as it was booted and then its own
// values, and the 50 must still run side by side. The next request of a
// world finds what its last one left, and outside every world the app is
// as it was booted.
func TestWorldKeepGivesEachRequestItsOwnApp(t *testing.T) {
	addr := startShared(t, "fibers")
	const n = 50
	start := time.Now()
	first := together[sharedVisit](t, n, func(i int) string { return fmt.Sprintf("http://%s/login?name=u%d", addr, i) })
	elapsed := time.Since(start)
	left := map[int]string{}
	for i, r := range first {
		name := fmt.Sprintf("u%d", i)
		if !booted(r.Before) || !own(r.After, name, name, 1) {
			t.Errorf("request %d: before %s, after %s, want the app as booted and then its own values", i, r.Before, r.After)
		}
		left[r.Seat] = name
	}
	if len(left) != n {
		t.Errorf("%d requests in flight ran in %d worlds", n, len(left))
	}
	t.Logf("%d requests on one booted app, each in its world, each waiting 200 ms, on 1 PHP thread: %s", n, elapsed.Round(time.Millisecond))
	if elapsed > time.Second {
		t.Errorf("took %s: the requests did not run side by side", elapsed)
	}

	firsts, handled := map[int]string{}, map[int]int{}
	for seat, name := range left {
		firsts[seat], handled[seat] = name, 1
	}
	for i := range 5 {
		var r sharedVisit
		name := fmt.Sprintf("next%d", i)
		decode(t, fetchBody(t, "http://"+addr+"/login?name="+name), &r)
		if !own(r.Before, left[r.Seat], firsts[r.Seat], handled[r.Seat]) || !own(r.After, name, firsts[r.Seat], handled[r.Seat]+1) {
			t.Errorf("the next request in world %d: before %s, after %s, want what %s left and then its own, the readonly first still %s",
				r.Seat, r.Before, r.After, left[r.Seat], firsts[r.Seat])
		}
		left[r.Seat], handled[r.Seat] = name, handled[r.Seat]+1
	}

	var outside struct {
		sharedState
		Requests, Values, Again int
	}
	decode(t, fetchBody(t, "http://"+addr+"/outside"), &outside)
	if !booted(outside.sharedState) {
		t.Errorf("outside every world the app is %s, want it as booted", outside.sharedState)
	}
	// What an ArrayObject holds is no declared property: one for the thread.
	if outside.Requests != n+5 {
		t.Errorf("the thread's ArrayObject counted %d requests, want all %d", outside.Requests, n+5)
	}
	// The app's two objects have 9 declared properties, and the example's two
	// classes with a static have 1 each (Seat, Booted): the enum case and the
	// ArrayObject are left as they are, and keeping the same objects again
	// adds nothing.
	if outside.Values != 11 || outside.Again != outside.Values {
		t.Errorf("a world has %d values, and %d after the objects were kept again, want 11 both times", outside.Values, outside.Again)
	}
}

// A new world starts with the app as it was booted, whatever the requests
// before it did there.
func TestWorldKeepStartsANewWorldAsBooted(t *testing.T) {
	addr := startShared(t, "fibers")
	got := together[sharedVisit](t, 10, func(i int) string { return fmt.Sprintf("http://%s/fresh?name=f%d", addr, i) })
	got = append(got, together[sharedVisit](t, 10, func(i int) string { return fmt.Sprintf("http://%s/fresh?name=f%d", addr, i) })...)
	for i, r := range got {
		if name := fmt.Sprintf("f%d", i%10); !booted(r.Before) || !own(r.After, name, name, 1) {
			t.Errorf("request %d in a new world: before %s, after %s, want the app as booted and then its own values", i, r.Before, r.After)
		}
	}
}

// keep() is for the code that booted the app, outside every world: inside
// one the slots hold that world's values, which are not where the others
// start.
func TestWorldKeepIsRefusedInsideAWorld(t *testing.T) {
	addr := startShared(t, "fibers")
	var got struct{ Error *string }
	decode(t, fetchBody(t, "http://"+addr+"/inside"), &got)
	if want := `Cairo\World::keep() is for the code outside every world`; got.Error == nil || *got.Error != want {
		t.Errorf("keep() inside a world: %v, want the error %q", got.Error, want)
	}
}

// Where one request runs at a time on a thread, the kept objects move with
// the world all the same: an isolated thread's one world finds what its
// last request left, and classic mode boots the app for each request.
func TestWorldKeepInTheOtherModes(t *testing.T) {
	for _, mode := range []string{"isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			addr := startShared(t, mode)
			for i := range 3 {
				var r sharedVisit
				name := fmt.Sprintf("m%d", i)
				decode(t, fetchBody(t, "http://"+addr+"/login?name="+name), &r)
				found := booted(r.Before)
				if mode == "isolated" && i > 0 {
					found = own(r.Before, fmt.Sprintf("m%d", i-1), "m0", i)
				}
				first, handled := name, 1
				if mode == "isolated" {
					first, handled = "m0", i+1
				}
				if !found || !own(r.After, name, first, handled) {
					t.Errorf("request %d: before %s, after %s", i, r.Before, r.After)
				}
				var outside sharedState
				decode(t, fetchBody(t, "http://"+addr+"/outside"), &outside)
				if !booted(outside) {
					t.Errorf("outside every world the app is %s, want it as booted", outside)
				}
			}
		})
	}
}

// What keep() must get right about PHP's objects (a parent's private
// property, typed references, readonly, unset, the property table, clones,
// serialization, the collector, a world that is freed, objects kept later,
// and PHP 8.4's hooks and lazy objects), which the server checks from
// inside, twice: the second round finds what the first left with the thread.
func TestWorldKeepAndPHPsObjects(t *testing.T) {
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "testdata/world-keep-edges/server.php", "--threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	for round := range 2 {
		var got struct {
			Failed []string
			Checks int
		}
		decode(t, fetchBody(t, "http://"+addr+"/edges"), &got)
		if len(got.Failed) > 0 || got.Checks < 20 {
			t.Errorf("round %d: %d checks, failed: %q", round, got.Checks, got.Failed)
		}
	}
}

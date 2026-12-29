package test

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// sharedServer serves examples/shared on four PHP threads in mode.
func sharedServer(t *testing.T, mode string) nonblockingServer {
	t.Helper()
	return serveArgsIn(t, "", freeAddr(), []string{"../examples/shared/server.php", "--offload-threads", "1"}, "CAIRO_MODE="+mode, "CAIRO_THREADS=4")
}

// An Atomic is one for the server: 400 requests that come 40 at a time, on
// four PHP threads, each add one, and none is lost between two threads. An
// offload thread adds to the same one.
func TestAnAtomicIsOneForEveryThread(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := sharedServer(t, mode)
			for round := 0; round < 10; round++ {
				if _, err := s.together(40, "/hit?s=0.01", `"hits"`); err != nil {
					t.Fatal(err)
				}
			}
			var got struct{ Hits, Threads int }
			decode(t, mustFetch(t, s, "/hits"), &got)
			if got.Hits != 400 {
				t.Errorf("400 requests counted %d", got.Hits)
			}
			if got.Threads < 2 {
				t.Fatalf("%d thread served the requests: the test showed nothing of two threads", got.Threads)
			}
			if body := mustFetch(t, s, "/hit/offload"); body != `{"hits":410}` {
				t.Errorf("an offload thread that adds 10: %s", body)
			}
		})
	}
}

// An Atomic holds a float or a bool as it holds an int: 200 sales on four
// threads lose no addition, and the flag that closes the shop is every
// thread's.
func TestAnAtomicHoldsAFloatOrABool(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := sharedServer(t, mode)
			for round := 0; round < 5; round++ {
				if _, err := s.together(40, "/sale?price=0.25", `"revenue"`); err != nil {
					t.Fatal(err)
				}
			}
			if body := mustFetch(t, s, "/sale?price=0.5"); body != `{"revenue":50.5}` {
				t.Errorf("200 sales of 0.25 and one of 0.5: %s", body)
			}
			if body := mustFetch(t, s, "/close"); body != `{"was open":true}` {
				t.Errorf("closing: %s", body)
			}
			if _, err := s.together(20, "/sale", `{"closed":true}`); err != nil {
				t.Error(err)
			}
			if body := mustFetch(t, s, "/close"); body != `{"was open":false}` {
				t.Errorf("closing again: %s", body)
			}
		})
	}
}

// A Map is one for the server: a value that one thread stored is what the
// others load, and a value that requests on four threads change with
// compareAndSwap() loses no change.
func TestAMapIsOneForEveryThread(t *testing.T) {
	s := sharedServer(t, "fibers")
	// Forty ask at once for a rate that nobody has: several threads fetch
	// it, and all of them answer with the one that was stored first.
	filled, asked := map[int]bool{}, map[int]bool{}
	for _, body := range fetchTogether(t, s, 40, "/rate?of=EUR") {
		var got struct{ By, Asked int }
		decode(t, body, &got)
		filled[got.By], asked[got.Asked] = true, true
	}
	if len(filled) != 1 || len(asked) < 2 {
		t.Errorf("the rate was filled by threads %v and asked for on threads %v: want one that filled it for several", filled, asked)
	}
	for round := 0; round < 5; round++ {
		if _, err := s.together(40, fmt.Sprintf("/visit?page=p%d", round%2), `"count"`); err != nil {
			t.Fatal(err)
		}
	}
	if body := mustFetch(t, s, "/visits"); body != `{"p0":120,"p1":80}` {
		t.Errorf("200 visits of two pages: %s", body)
	}
}

// In a script the classes are what they are in a server: every value comes
// back as it went in, a comparison is of type and value, and each of Go's
// limits is an exception.
func TestSharedValuesInAScript(t *testing.T) {
	want := strings.Join([]string{
		`atomic: [5,7,4,4,false,true,11,true,0,true]`,
		`a float and a bool: [1.75,2.75,2.75,false,true,1,true,true,true,true,1,0,true]`,
		`another type: {"a float for an int":"TypeError","a bool for an int":"TypeError","an int for a float":"allowed","an int for a bool":"TypeError","a bool added to":"LogicException","an int asked for as a float":"LogicException","a float asked for as an int":"LogicException","a bool asked for as it is":"allowed"}`,
		`values: same, 12 keys`,
		`keys: ["nine","nine","none",null,"none",null]`,
		`loadOrStore: ["first",false,"first",true]`,
		`swap: ["none",1,2]`,
		`compare: [false,false,true,false,false,true,true,3,false,true,"gone"]`,
		`delete: [7,"none",null,"none"]`,
		`range: stopped after 3, all of another {"a":1,"b":2}`,
		`clear: 11 keys, then 0, and the other map still has 2`,
		`limits: {"no name":"LengthException","long name":"LengthException","name of 255":"allowed","value":"LengthException","key":"LengthException","compared":"LengthException","full":"OverflowException","kept":67,"room again":"allowed","names":"OverflowException","a name that is there":"allowed","maps have their own":"allowed"}`,
		`a closure: Serialization of 'Closure' is not allowed`,
	}, "\n") + "\n"
	got := runCLI(t, cliRun{args: []string{"php", "testdata/shared/script.php"}})
	if got.status != 0 || got.stdout != want {
		t.Errorf("status %d, stdout:\n%s\nwant:\n%s\nstderr: %s", got.status, got.stdout, want, got.stderr)
	}
}

// fetchTogether makes n requests of path at once: their bodies.
func fetchTogether(t *testing.T, s nonblockingServer, n int, path string) []string {
	t.Helper()
	bodies := make([]string, n)
	var wg sync.WaitGroup
	for i := range bodies {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bodies[i], _ = s.fetch(path)
		}()
	}
	wg.Wait()
	return bodies
}

// mustFetch is the body of path, which must answer 200.
func mustFetch(t *testing.T, s nonblockingServer, path string) string {
	t.Helper()
	body, err := s.fetch(path)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

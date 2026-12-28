package test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// defer() in a script: when its calls run, in which order, with what, and
// whose they are. Twice, because opcache and its JIT compile the functions
// that defer as any other.
func TestDeferRunsWhenItsFunctionEnds(t *testing.T) {
	want := strings.Join([]string{
		`ways to write it: body, spread arguments, named arguments, a string, capitals, the namespace, the whole name, an alias, its name, returned`,
		`what it is given: arrow function then, reference later, argument then`,
		`an exception: cleaned, thrown on line 61`,
		`deferred calls that throw: the one between them ran, first, second, the function's`,
		`the same exception twice: one object, once`,
		`a loop: after the loop, turn 2, turn 1, turn 0`,
		`functions in a function: in it, closure, in it, arrow function, callback 1, callback 2, end of the body, function`,
		`recursion: 0, 1, 2, 3`,
		`a branch: yes, deferred, no`,
		`a generator: 1, 2, gone, left at 1, gone`,
		`methods: front closed, front open, knock, who is it, its own defer(), anonymous class`,
		`eval(): body, deferred`,
		`what is no deferred call: refused, refused, a TypeError on line 222`,
		`tasks, and a deferred call that waits: one, two, unlocked`,
		`what it holds goes after them: deferred, parameter, set before, set after, deferred, parameter, set before, set after, returned by reference`,
		`and after an exception: deferred, set before, set after, thrown, parameter`,
		`its variables: deferred, mine`,
		`exit(): deferred`,
		`outside every function: at the end of the script, after exit()`,
	}, "\n") + "\n"
	jit := []string{"-d", "opcache.enable_cli=1", "-d", "opcache.jit=tracing", "-d", "opcache.jit_buffer_size=16M", "-d", "opcache.jit_hot_func=1", "-d", "opcache.jit_hot_loop=1"}
	for name, flags := range map[string][]string{"interpreted": nil, "compiled": jit} {
		t.Run(name, func(t *testing.T) {
			got := runCLI(t, cliRun{args: append(append([]string{"php"}, flags...), "testdata/defer/script.php")})
			if got.status != 3 || got.stdout != want {
				t.Errorf("status %d, want 3, stdout:\n%s\nwant:\n%s\nstderr: %s", got.status, got.stdout, want, got.stderr)
			}
		})
	}
}

// A deferred call can wait with the collector at work in other tasks
// meanwhile, and that of an arrow function too, which runs in a destructor,
// where PHP before 8.4 refuses every wait because of its collector. It is
// refused only where the collector runs it itself, or before 8.4 where the
// function runs under a destructor of the app's.
func TestADeferredCallThatWaitsAndTheCollector(t *testing.T) {
	under := "waited"
	if phpVersionID(t) < 80400 {
		under = "refused"
	}
	want := `collected while others waited: 400 of 400 right
its variables in a cycle: waited, ran, left
an arrow function: waited, ran, left
run by the collector: left, refused, ran
under a destructor: ` + under + `, ran
after it: waited
`
	if got := runCLI(t, cliRun{args: []string{"php", "testdata/defer/collector.php"}}); got.status != 0 || got.stdout != want {
		t.Errorf("status %d, stdout:\n%s\nwant:\n%s\nstderr: %s", got.status, got.stdout, want, got.stderr)
	}
}

// A property's hook has its own deferred calls, also one that is an
// expression.
func TestDeferInAPropertyHook(t *testing.T) {
	if phpVersionID(t) < 80400 {
		t.Skip("PHP has property hooks from 8.4 on")
	}
	want := "now open was closed\n, reads readopen\n, counted1\n"
	if got := runCLI(t, cliRun{args: []string{"php", "testdata/defer/hooks.php"}}); got.status != 0 || got.stdout != want {
		t.Errorf("status %d, stdout:\n%s\nwant:\n%s\nstderr: %s", got.status, got.stdout, want, got.stderr)
	}
}

// Only a call of Cairo\defer is Cairo's, by the imports and the namespace
// it is written in: another library's function of that name is left alone.
func TestDeferIsCairosByItsName(t *testing.T) {
	const want = `Other\Queue: other other cairo
Uses\Other: other other cairo
Uses\Both: other other cairo cairo
Cairo: cairo cairo
none: cairo
`
	if got := runCLI(t, cliRun{args: []string{"php", "testdata/defer/names.php"}}); got.status != 0 || got.stdout != want {
		t.Errorf("status %d, stdout:\n%s\nwant:\n%s\nstderr: %s", got.status, got.stdout, want, got.stderr)
	}
}

// With no scheduler a function's end is where it was, and a script has none
// that defer() could wait for.
func TestDeferWithNoScheduler(t *testing.T) {
	const script = `use function Cairo\defer;
function f() { defer(fn () => print("deferred, ")); print("body, "); }
f();
try { defer(fn () => print("never")); } catch (LogicException) { print("refused"); }`
	got := runCLI(t, cliRun{args: []string{"php", "-r", script}, env: []string{"CAIRO_SCHEDULER=off"}})
	if want := "body, deferred, refused"; got.status != 0 || got.stdout != want {
		t.Errorf("status %d, stdout %q, want %q, stderr %q", got.status, got.stdout, want, got.stderr)
	}
}

// What a request's functions opened is closed by the time the answer is
// there, after an exception too, and a request that is stopped at its
// deadline, past every finally, runs what it deferred.
func TestDeferInARequest(t *testing.T) {
	for _, mode := range tasksModes {
		t.Run(mode, func(t *testing.T) {
			s := serveOnOneThread(t, "../examples/defer/server.php", "CAIRO_MODE="+mode, "CAIRO_TIMEOUT=0.5")
			for _, c := range []struct {
				path   string
				status int
				want   string
			}{
				{"/report?rows=3", 200, `{"bytes":18,"cleaned":["row 3","row 2","row 1","file closed"]}`},
				{"/report?rows=0", 422, `{"error":"a report has a row at least","cleaned":["file closed"]}`},
				{"/state", 200, `{"open":0,"free":true}`},
				{"/spin", 504, "gateway timeout"},
				{"/state", 200, `{"open":0,"free":true}`},
			} {
				if status, got := s.answer(t, c.path); status != c.status || got != c.want {
					t.Errorf("%s: %d %s, want %d %s", c.path, status, got, c.status, c.want)
				}
			}
			if s.lines("spin: closed", 1) != 1 || s.lines("spin: rolled back", 1) != 1 ||
				strings.Index(s.logs.String(), "spin: rolled back") > strings.Index(s.logs.String(), "spin: closed") {
				t.Errorf("the request that was stopped did not run both deferred calls, the last one first\n%s", s.logs.String())
			}
		})
	}
}

// 50 requests whose deferred call waits a second, on one PHP thread, take
// about a second: the wait at the end of a function suspends its fiber alone.
func TestADeferredCallThatWaitsSuspendsOnlyItsFiber(t *testing.T) {
	s := serveOnOneThread(t, "../examples/defer/server.php")
	took, err := s.together(50, "/wait?s=1", "waited")
	if err != nil {
		t.Fatal(err)
	}
	if took > 3*time.Second {
		t.Errorf("50 requests that wait 1 s took %v on one thread", took)
	}
}

// Deferred calls of a request that is being stopped, and one of them goes
// wrong: it throws, never ends, exits, or waits, which its context allows no
// more. The others run, the answer is the deadline's, and the thread serves.
func TestDeferredCallsOfAStoppedRequest(t *testing.T) {
	for _, mode := range tasksModes {
		t.Run(mode, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/defer/server.php", "CAIRO_MODE="+mode)
			ways := []string{"", "exception", "loop", "exit", "wait"}
			for i, by := range ways {
				if status, got := s.answer(t, "/stopped?by="+by); status != 504 {
					t.Errorf("by %q: %d %s, want 504", by, status, got)
				}
				if first, last := s.lines("first to run", i+1), s.lines("last to run", i+1); first != i+1 || last != i+1 {
					t.Fatalf("by %q: %d and %d deferred calls have run, want %d each\n%s", by, first, last, i+1, s.logs.String())
				}
				if status, got := s.answer(t, "/"); status != 200 || got != "ok" {
					t.Errorf("after %q: %d %s", by, status, got)
				}
			}
			if n := s.lines("a deferred call failed while its request was stopped", 2); n != 2 {
				t.Errorf("the log tells of %d deferred calls that failed, want 2 (one threw, one waited)\n%s", n, s.logs.String())
			}
			if status, got := s.answer(t, "/deep"); status != 504 {
				t.Errorf("/deep: %d %s, want 504", status, got)
			}
			s.lines("level 3", 1)
			at := -1
			for _, level := range []string{"level 0", "level 1", "level 2", "level 3"} {
				next := strings.Index(s.logs.String(), level)
				if next <= at {
					t.Errorf("%s did not run after the functions that it called\n%s", level, s.logs.String())
				}
				at = next
			}
			// exit() ends the thread's PHP request, after what was deferred.
			s.answer(t, "/exit")
			if n := s.lines("after exit()", 1); n != 1 {
				t.Errorf("exit() ran %d deferred calls, want 1\n%s", n, s.logs.String())
			}
			// server.php defers outside every function, where nothing ends.
			if s.lines("server.php: refused", 1) == 0 || s.lines("server.php: taken", 0) != 0 {
				t.Errorf("a deferred call of server.php itself was taken\n%s", s.logs.String())
			}
		})
	}
}

// A folder's script has defer() with nothing of the runtime loaded.
func TestDeferInAFolderOfScripts(t *testing.T) {
	addr := freeAddr()
	s := serveIn(t, "", addr, []string{"testdata/defer/site", "--listen", addr, "--timeout", "300ms"})
	for _, c := range []struct {
		path   string
		status int
		want   string
	}{
		{"/", http.StatusOK, "body, deferred, returned"},
		{"/?script=1", http.StatusOK, "body, deferred, returned"},
		{"/?spin=1", http.StatusGatewayTimeout, "gateway timeout"},
		{"/", http.StatusOK, "body, deferred, returned"},
	} {
		if status, got := s.answer(t, c.path); status != c.status || got != c.want {
			t.Errorf("%s: %d %q, want %d %q", c.path, status, got, c.status, c.want)
		}
	}
	if s.lines("the script is over", 1) != 1 || s.lines("the script was stopped", 1) != 1 {
		t.Errorf("a deferred call of a script did not run\n%s", s.logs.String())
	}
}

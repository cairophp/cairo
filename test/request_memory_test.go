package test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// needsRequestMemory skips a test of memory_limit for each request: a PHP
// before 8.3 has no error that can be raised once the allocation is over.
func needsRequestMemory(t *testing.T) {
	t.Helper()
	needsMemoryLimit(t)
	if !hasHardLimit(t) {
		t.Skip("this PHP raises its memory error inside the allocation")
	}
}

type memoryUsage struct {
	Bytes      int
	Destructed int
	Level      int
}

func (p *program) usage() memoryUsage {
	p.t.Helper()
	var u memoryUsage
	if err := json.Unmarshal([]byte(p.get("/usage")), &u); err != nil {
		p.t.Fatal(err)
	}
	return u
}

// A request that passes memory_limit gets a 500, wherever PHP noticed it, and
// nobody else does: the request beside it is answered, the objects that went
// have run their destructors, and the thread keeps nothing of it.
//
// What the JIT compiles first changes from start to start: it finds its
// counters by address, and several places share one. A loop that calls a
// function which was compiled before it becomes a ring of traces with no place
// where PHP looks for an interrupt, unless it calls a function of PHP's own
// (AGENTS.md, request_memory.c). So each way of the server's has such a call,
// and the third run has the functions compiled first.
func TestAHeavyRequestEndsAlone(t *testing.T) {
	needsRequestMemory(t)
	ways := []string{"loop", "call", "foreach", "iterator", "string", "to_string", "getter", "sort", "arguments", "fast_call", "one_call",
		"recursion", "finally", "silence", "task", "fiber", "pool", "waits", "destructor"}
	runs := map[string][]string{
		"tracing": {"-d", "opcache.jit=tracing"},
		"disable": {"-d", "opcache.jit=disable"},
		"functions_first": {"-d", "opcache.jit=tracing", "-d", "opcache.jit_hot_func=2", "-d", "opcache.jit_hot_loop=250",
			"-d", "opcache.jit_hot_return=2", "-d", "opcache.jit_hot_side_exit=2"},
	}
	for jit, settings := range runs {
		t.Run("jit="+jit, func(t *testing.T) {
			p := serveProgram(t, "", slices.Concat([]string{"-d", "memory_limit=64M"}, settings, []string{"testdata/request-memory/server.php"}))
			p.get("/light/2")
			for _, way := range ways {
				t.Run(way, func(t *testing.T) {
					p.t = t
					heavy := func() {
						if status, body := getBody(t, "http://"+p.addr+"/heavy/"+way); status != 500 {
							t.Fatalf("status %d: %.100s\n%s", status, body, p.logs.String())
						}
					}
					for range 2 { // the tables of the thread have the size they need
						heavy()
						p.get("/light/2")
					}
					before := p.usage()
					beside := make(chan string)
					go func() {
						_, body := getBody(t, "http://"+p.addr+"/light/10")
						beside <- body
					}()
					for range 4 {
						heavy()
					}
					if body := <-beside; body != fmt.Sprint(10<<20) {
						t.Errorf("the request beside it got %.200q", body)
					}
					after := p.usage()
					if grown := after.Bytes - before.Bytes; grown > 24<<10 {
						t.Errorf("the thread has %d bytes more after 4 such requests", grown)
					}
					if after.Level != before.Level {
						t.Errorf("error_reporting is %d, want %d", after.Level, before.Level)
					}
					if n := after.Destructed - before.Destructed; n != 4 && way != "string" && way != "to_string" && way != "getter" &&
						way != "arguments" && way != "fast_call" && way != "one_call" && way != "recursion" && way != "silence" {
						t.Errorf("%d objects ran their destructor, want 4", n)
					}
				})
			}
			p.t = t
			logs := p.logs.String()
			if n, want := strings.Count(logs, "Allowed memory size of 67108864 bytes exhausted (tried to allocate"), 6*len(ways); n != want {
				t.Errorf("%d errors in the log, want %d", n, want)
			}
			if strings.Contains(logs, "level=ERROR") || strings.Contains(logs, "level=WARN") {
				t.Errorf("the log has more than the errors of the requests:\n%s", logs)
			}
			if status := p.stop(); status != 0 {
				t.Errorf("exit status %d", status)
			}
		})
	}
}

// What a request deferred runs after its answer, outside the handler: it
// fails alone there too, and what is deferred beside it still runs.
func TestADeferredCallPastMemoryLimit(t *testing.T) {
	needsRequestMemory(t)
	p := serveProgram(t, "", []string{"-d", "memory_limit=32M", "testdata/request-memory/server.php"})
	for range 3 {
		if body := p.get("/deferred"); body != "answered" {
			t.Errorf("got %q", body)
		}
	}
	waitUntil(t, "each callback fails alone", func() bool {
		return strings.Count(p.logs.String(), "cairo: deferred callback failed: Error: Allowed memory size of 33554432 bytes exhausted") == 3
	})
	if n := p.usage().Destructed; n != 300 {
		t.Errorf("the other callbacks counted to %d, want 300", n)
	}
	if status := p.stop(); status != 0 {
		t.Errorf("exit status %d", status)
	}
}

// Requests that are each within memory_limit and together far past it, on one
// thread at a time.
func TestRequestsTogetherPastMemoryLimit(t *testing.T) {
	needsRequestMemory(t)
	for _, threads := range []string{"1", "2"} {
		t.Run("threads="+threads, func(t *testing.T) {
			p := serveProgram(t, "", []string{"-d", "memory_limit=32M", "testdata/request-memory/server.php"}, "THREADS="+threads)
			var wg sync.WaitGroup
			for range 24 {
				wg.Go(func() {
					if status, body := getBody(t, "http://"+p.addr+"/light/8"); status != 200 || body != fmt.Sprint(8<<20) {
						t.Errorf("status %d: %.200s", status, body)
					}
				})
			}
			wg.Wait()
			if status := p.stop(); status != 0 {
				t.Errorf("exit status %d", status)
			}
		})
	}
}

// What the code keeps in statics is nobody's request: a thread that has come
// to memory_limit with it is replaced, between two requests.
func TestAThreadFullOfStaticsIsReplaced(t *testing.T) {
	needsRequestMemory(t)
	p := serveProgram(t, "", []string{"-d", "memory_limit=64M", "testdata/request-memory/server.php"}, "THREADS=2")
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(p.logs.String(), "reason=memory_limit") {
		if time.Now().After(deadline) {
			t.Fatalf("no thread was replaced\n%s", p.logs.String())
		}
		p.get("/keep")
	}
	for range 20 {
		p.get("/keep")
	}
	if status := p.stop(); status != 0 {
		t.Errorf("exit status %d\n%s", status, p.logs.String())
	}
}

// ini_set('memory_limit') in a request is the request's own, while others run
// beside it, and is over with it.
func TestARequestSetsItsOwnMemoryLimit(t *testing.T) {
	needsRequestMemory(t)
	for _, threads := range []string{"1", "2"} {
		t.Run("threads="+threads, func(t *testing.T) {
			p := serveProgram(t, "", []string{"-d", "memory_limit=32M", "testdata/request-memory/server.php"}, "THREADS="+threads)
			requests := []struct {
				path, body string
				status     int
			}{
				{"/limit/32M/20", `["32M","32M","32M",false]`, 200},
				{"/limit/32M/40", "", 500},
				{"/limit/96M/60", `["32M","32M","96M",false]`, 200},
				{"/limit/-1/80", `["32M","32M","-1",false]`, 200},
				{"/limit/12M/8", `["32M","32M","12M",false]`, 200},
				{"/limit/12M/20", "", 500},
				{"/limit/64M/0", `["32M","32M","64M",null]`, 200},
			}
			var wg sync.WaitGroup
			for range 3 {
				for _, r := range requests {
					wg.Go(func() {
						if status, body := getBody(t, "http://"+p.addr+r.path); status != r.status || r.body != "" && strings.TrimSpace(body) != r.body {
							t.Errorf("%s: status %d and %.200s, want %d and %s", r.path, status, body, r.status, r.body)
						}
					})
				}
			}
			wg.Wait()
			for _, limit := range []string{"33554432", "12582912"} {
				if n := strings.Count(p.logs.String(), "Allowed memory size of "+limit+" bytes exhausted"); n != 3 {
					t.Errorf("%d errors name a limit of %s bytes, want 3", n, limit)
				}
			}
			if status := p.stop(); status != 0 {
				t.Errorf("exit status %d", status)
			}
		})
	}
}

// PHP does not always write into a frame which opcode it is at. It reads it
// there for its error when code that calls itself runs out of memory, and
// what it found in memory that was used before ended the process
// (internal/core/executed_line.c).
func TestRecursionRunsOutOfMemory(t *testing.T) {
	needsRequestMemory(t)
	for _, jit := range []string{"tracing", "disable"} {
		t.Run("jit="+jit, func(t *testing.T) { recursionRunsOutOfMemory(t, jit) })
	}
}

func recursionRunsOutOfMemory(t *testing.T, jit string) {
	t.Helper()
	p := serveProgram(t, "", []string{"-d", "memory_limit=64M", "-d", "opcache.jit=" + jit, "testdata/request-memory/server.php"})
	for range 6 {
		for _, way := range []string{"string", "sort", "arguments", "recursion", "recursion", "recursion", "recursion", "recursion"} {
			var beside sync.WaitGroup
			beside.Go(func() { getBody(t, "http://"+p.addr+"/light/2") })
			if status, _ := getBody(t, "http://"+p.addr+"/heavy/"+way); status != 500 {
				t.Fatalf("%s: status %d\n%s", way, status, p.logs.String())
			}
			beside.Wait()
		}
	}
	if status := p.stop(); status != 0 {
		t.Errorf("exit status %d", status)
	}
}

// PHP tells by its interrupt flag whether the opcode that was next had begun
// as a request ends, and other threads set the same flag (a deadline, the
// time slices): one that did in that moment had PHP free a value that was
// freed before, which ended the process (internal/core/interrupt_flag.c).
func TestAnInterruptAsAHeavyRequestEnds(t *testing.T) {
	needsRequestMemory(t)
	needsNative(t)
	for _, jit := range []string{"tracing", "disable"} {
		t.Run("jit="+jit, func(t *testing.T) {
			p := serveProgram(t, "", []string{"-d", "memory_limit=64M", "-d", "opcache.jit=" + jit, "testdata/request-memory/server.php"})
			p.get("/late")
			for range 6 {
				for _, way := range []string{"call", "loop", "destructor", "call", "waits", "iterator", "call"} {
					if status, body := getBody(t, "http://"+p.addr+"/heavy/"+way); status != 500 {
						t.Fatalf("%s: status %d: %.100s\n%s", way, status, body, p.logs.String())
					}
					if way != "call" {
						continue
					}
					if last := p.get("/last"); !strings.HasPrefix(last, "name") || !strings.HasSuffix(last, "x") {
						t.Fatalf("a string that is still held was freed: it is %q", last)
					}
				}
			}
			if status := p.stop(); status != 0 {
				t.Errorf("exit status %d", status)
			}
		})
	}
}

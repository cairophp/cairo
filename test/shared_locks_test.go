package test

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

var sharedModes = []string{"fibers", "isolated", "classic"}

// leftServer serves testdata/shared-locks, the ways a named lock is left
// taken, on two PHP threads in mode.
func leftServer(t *testing.T, mode string) nonblockingServer {
	t.Helper()
	s := serveArgsIn(t, "", freeAddr(), []string{"testdata/shared-locks/server.php"}, "CAIRO_MODE="+mode, "CAIRO_THREADS=2")
	t.Cleanup(http.DefaultClient.CloseIdleConnections)
	return s
}

// allFree waits until the lock and both permits of testdata/shared-locks
// are free, as every thread sees them.
func (s nonblockingServer) allFree(t *testing.T, after string) {
	t.Helper()
	var last string
	waitUntil(t, "the lock and the permits to be free after "+after, func() bool {
		for i := 0; i < 4; i++ {
			body, err := s.fetch("/free")
			if last = body; err != nil || body != "[true,2,true]" {
				return false
			}
		}
		return true
	})
	if t.Failed() {
		t.Logf("/free answered %s\n%s", last, s.logs.String())
	}
}

// inside is what a request of examples/shared answers that was inside a
// section: how many were inside with it, itself included, and its thread.
type inside struct{ Inside, Thread int }

// sections asks for path n times at once: the most that were inside at a
// time, and on how many threads the requests ran.
func sections(t *testing.T, s nonblockingServer, path string, n int) (most, threads int) {
	t.Helper()
	seen := map[int]bool{}
	for _, body := range s.each(t, numbered(path+"&i=", n)) {
		var got inside
		decode(t, body, &got)
		most = max(most, got.Inside)
		seen[got.Thread] = true
	}
	return most, len(seen)
}

// A Mutex with a name is one for the server: of 60 requests on four
// threads, one is inside at a time.
func TestASharedMutexLetsOneTaskOfTheServerIn(t *testing.T) {
	for _, mode := range sharedModes {
		t.Run(mode, func(t *testing.T) {
			s := channelServer(t, mode, 4)
			most, threads := sections(t, s, "/rebuild?s=0.005", 60)
			if most != 1 {
				t.Errorf("%d requests were inside the section at a time", most)
			}
			if threads < 2 {
				t.Fatalf("%d thread served the requests: the test showed nothing of two threads", threads)
			}
		})
	}
}

// A Semaphore with a name has its permits once for the server: three of
// the requests of four threads are inside at a time.
func TestASharedSemaphoreLimitsTheServer(t *testing.T) {
	for _, mode := range sharedModes {
		t.Run(mode, func(t *testing.T) {
			s := channelServer(t, mode, 4)
			most, threads := sections(t, s, "/export?s=0.02", 60)
			if most < 2 || most > 3 {
				t.Errorf("%d requests were inside at a time, with 3 permits", most)
			}
			if threads < 2 {
				t.Fatalf("%d thread served the requests: the test showed nothing of two threads", threads)
			}
		})
	}
}

// A Once with a name runs its function once for the server, and every
// thread has the value that it returned.
func TestASharedOnceRunsOnceForTheServer(t *testing.T) {
	for _, mode := range sharedModes {
		t.Run(mode, func(t *testing.T) {
			s := channelServer(t, mode, 4)
			by, asked := 0, map[int]bool{}
			for round := 0; round < 3; round++ {
				for _, body := range s.each(t, numbered("/settings?i=", 30)) {
					var got struct{ Loads, By, Asked int }
					decode(t, body, &got)
					if by == 0 {
						by = got.By
					}
					if got.Loads != 1 || got.By != by {
						t.Fatalf("the settings were loaded once, by thread %d, and a request has: %s", by, body)
					}
					asked[got.Asked] = true
				}
			}
			if len(asked) < 2 {
				t.Fatalf("%d thread served the requests: the test showed nothing of two threads", len(asked))
			}
		})
	}
}

// A wait for a named lock suspends its fiber alone: 50 requests on ONE PHP
// thread go through the section one by one while the thread answers other
// requests, and 50 that give up do so together.
func TestAWaitForASharedLockSuspendsItsFiber(t *testing.T) {
	s := channelServer(t, "fibers", 1)
	start := time.Now()
	var most int
	var waiting sync.WaitGroup
	waiting.Add(1)
	go func() {
		defer waiting.Done()
		most, _ = sections(t, s, "/rebuild?s=0.02", 50)
	}()
	time.Sleep(200 * time.Millisecond)
	for i := 0; i < 5; i++ {
		asked := time.Now()
		if body := mustFetch(t, s, "/ping"); body != "pong" || time.Since(asked) > 300*time.Millisecond {
			t.Errorf("the thread answered %q after %v while 50 requests waited for the lock", body, time.Since(asked))
		}
	}
	waiting.Wait()
	if most != 1 {
		t.Errorf("%d requests were inside the section at a time", most)
	}
	if took := time.Since(start); took < time.Second || took > 4*time.Second {
		t.Errorf("50 requests of 20 ms each, one at a time, took %v", took)
	}

	left := leftServer(t, "fibers")
	held := make(chan string, 1)
	go func() {
		body, _ := left.fetch("/hold?s=1.5")
		held <- body
	}()
	time.Sleep(200 * time.Millisecond)
	start = time.Now()
	for _, body := range left.each(t, numbered("/wait?for=0.3&i=", 50)) {
		if body != "gave up" {
			t.Errorf("a wait of 0.3 s for a lock that is held: %q", body)
		}
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("50 waits of 0.3 s took %v", took)
	}
	if body := <-held; body != "held" {
		t.Errorf("the request that held the lock: %q", body)
	}
	left.allFree(t, "50 waits that gave up")
}

// 60 requests on two threads that take the lock 100 times each lose nothing
// of what they add under it: whoever has the lock has it alone, whether it
// waited for it or was faster than those that did.
func TestASharedLockThatTwoThreadsWantAllTheTime(t *testing.T) {
	for _, mode := range sharedModes {
		t.Run(mode, func(t *testing.T) {
			s := leftServer(t, mode)
			threads := map[string]bool{}
			for _, body := range s.each(t, numbered("/add?i=", 60)) {
				threads[body] = true
			}
			if body := mustFetch(t, s, "/sum"); body != "6000" {
				t.Errorf("60 requests that add 100 made %s", body)
			}
			if len(threads) < 2 {
				t.Fatalf("%d thread served the requests: the test showed nothing of two threads", len(threads))
			}
			s.allFree(t, "60 requests")
		})
	}
}

// A task that fails ends its request's wait for a named lock, as it ends one
// for a lock of the thread's own.
func TestAFailedTaskEndsTheWaitForASharedLock(t *testing.T) {
	s := leftServer(t, "fibers")
	held := make(chan string, 1)
	go func() {
		body, _ := s.fetch("/hold?s=1")
		held <- body
	}()
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	if body := mustFetch(t, s, "/failed"); body != "a task that failed" || time.Since(start) > 500*time.Millisecond {
		t.Errorf("the request whose task failed answered %q after %v", body, time.Since(start))
	}
	if body := <-held; body != "held" {
		t.Errorf("the request that held the lock: %q", body)
	}
	s.allFree(t, "a failed task")
}

// A named lock that is left taken is released for every thread: by a task
// that ends, by a request that ends, by a fatal error, which ends the PHP
// request with no code of the app run, and by a job of an offload thread.
func TestASharedLockThatIsLeftTaken(t *testing.T) {
	for _, mode := range sharedModes {
		t.Run(mode, func(t *testing.T) {
			s := leftServer(t, mode)
			s.allFree(t, "nothing")
			for _, c := range []struct{ path, want string }{
				{"/leak", "leaked"},
				{"/keep", "kept"},
				{"/offload", `[false,"this thread has not locked the shared mutex"]`},
			} {
				if body := mustFetch(t, s, c.path); body != c.want {
					t.Errorf("%s: %s", c.path, body)
				}
				s.allFree(t, c.path)
			}
			if got := s.lines("which were released for it", 3); got < 3 {
				t.Errorf("the log tells %d times of permits that were released, of 3\n%s", got, s.logs.String())
			}
			if resp, err := http.Get("http://" + s.addr + "/fatal"); err == nil {
				resp.Body.Close()
			}
			s.allFree(t, "a fatal error")
		})
	}
}

// A thread with no scheduler, an offload thread, waits for a named lock
// with the thread, and gets it when the request that had it lets go.
func TestAnOffloadThreadWaitsForASharedLock(t *testing.T) {
	s := leftServer(t, "fibers")
	held := make(chan string, 1)
	go func() {
		body, _ := s.fetch("/hold?s=0.5")
		held <- body
	}()
	time.Sleep(150 * time.Millisecond)
	start := time.Now()
	if body := mustFetch(t, s, "/offload/wait"); body != "locked on the offload thread" || time.Since(start) < 200*time.Millisecond {
		t.Errorf("the job answered %q after %v, with the lock held for 350 ms more", body, time.Since(start))
	}
	if body := <-held; body != "held" {
		t.Errorf("the request that held the lock: %q", body)
	}
	s.allFree(t, "the job")
}

// In a script the locks with a name are what they are in a server.
func TestSharedLocksInAScript(t *testing.T) {
	want := strings.Join([]string{
		`new: [true,true,false,true,false]`,
		`unlocked: ["LogicException","inside"]`,
		`permits: [1,false,true,3,"LogicException","LogicException"]`,
		`tasks: first in, first out, second in`,
		`once: ["RuntimeException","the script","the script",2,null]`,
		`a thread's own once: [{"kept":true},{"kept":true}]`,
		`refused: {"a cond on it":"LogicException","no name":"LengthException","no permits":"InvalidArgumentException","shared twice":"LogicException","a number of its own":"Error","cloned":"Error"}`,
	}, "\n") + "\n"
	for _, env := range [][]string{nil, {"CAIRO_SCHEDULER=off"}} {
		got := runCLI(t, cliRun{args: []string{"php", "testdata/shared/locks.php"}, env: env})
		if got.status != 0 || got.stdout != want {
			t.Errorf("%v: status %d, stdout:\n%s\nwant:\n%s\nstderr: %s", env, got.status, got.stdout, want, got.stderr)
		}
	}
}

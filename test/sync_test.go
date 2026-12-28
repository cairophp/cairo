package test

import (
	"strings"
	"testing"
	"time"
)

// syncServer serves examples/sync on one PHP thread in mode, with env.
func syncServer(t *testing.T, mode string, env ...string) nonblockingServer {
	t.Helper()
	return serveOnOneThread(t, "../examples/sync/server.php", append(env, "CAIRO_MODE="+mode)...)
}

// givenBack is how often the log tells of a task that ended with a lock or
// with permits.
func (s nonblockingServer) givenBack(want int) int {
	return s.lines("Cairo: a task ended with", want)
}

// A Mutex lets one request in at a time: 50 requests that each read the
// stock, wait 20 ms and write it lose no sale and take a second, and the
// thread answers other requests meanwhile, because a wait for the lock
// suspends its fiber alone.
func TestAMutexLetsOneTaskInAtATime(t *testing.T) {
	s := syncServer(t, "fibers")
	pinged := make(chan time.Duration, 1)
	go func() {
		time.Sleep(200 * time.Millisecond) // the 50 are waiting for the lock by now
		start := time.Now()
		if got, err := s.fetch("/ping"); err != nil || got != "pong" {
			pinged <- time.Hour
			return
		}
		pinged <- time.Since(start)
	}()
	took, err := s.together(50, "/stock/take?s=0.02", `"left"`)
	if err != nil {
		t.Fatal(err)
	}
	if took < time.Second {
		t.Errorf("50 requests that hold the lock for 20 ms each took %v: they were inside together", took)
	}
	if status, got := s.answer(t, "/stock"); status != 200 || got != `{"left":950}` {
		t.Errorf("after 50 sales of 1000: %d %s\n%s", status, got, s.logs.String())
	}
	if ping := <-pinged; ping > 500*time.Millisecond {
		t.Errorf("/ping took %v while requests waited for the lock: the thread waited with them", ping)
	}
	if n := s.givenBack(0); n != 0 {
		t.Errorf("the log tells of %d locks given back, and with() unlocked each\n%s", n, s.logs.String())
	}
}

// 50 requests that each wait half a second with one of 25 permits, on one
// PHP thread, take about a second: never more than 25 inside, and a wait
// for a permit suspends its fiber alone.
func TestASemaphoreLimitsWhatRunsTogether(t *testing.T) {
	s := syncServer(t, "fibers")
	took, err := s.together(50, "/limit?s=0.5", "within")
	if err != nil {
		t.Fatal(err)
	}
	if took < time.Second || took > 3*time.Second {
		t.Errorf("50 requests of 0.5 s, 25 at a time, took %v on one thread, want about a second", took)
	}
}

// A lock is given back when the task that took it ends, however it ended:
// a request stopped at its deadline runs no finally, and the lock of a
// thread would stay locked for every request after it.
func TestALockEndsWithItsTask(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated"} {
		t.Run(mode, func(t *testing.T) {
			s := syncServer(t, mode, "CAIRO_TIMEOUT=0.3")
			for i, c := range []struct {
				how    string
				status int
			}{{"return", 200}, {"throw", 500}, {"deadline", 504}} {
				if status, got := s.answer(t, "/leave?how="+c.how); status != c.status {
					t.Errorf("/leave?how=%s: %d %s, want %d", c.how, status, got, c.status)
				}
				if status, got := s.answer(t, "/held"); status != 200 || got != "free" {
					t.Fatalf("after a request that left by %s with the lock: %d %s\n%s", c.how, status, got, s.logs.String())
				}
				if n := s.givenBack(i + 1); n != i+1 {
					t.Errorf("after %s the log tells of %d locks given back, want %d\n%s", c.how, n, i+1, s.logs.String())
				}
			}
			// One that unlocked in its finally is told of nothing.
			if status, got := s.answer(t, "/leave?how=finally"); status != 200 || got != "left" {
				t.Errorf("/leave?how=finally: %d %s", status, got)
			}
			if status, got := s.answer(t, "/held"); status != 200 || got != "free" {
				t.Errorf("after a request that unlocked: %d %s", status, got)
			}
			if n := s.givenBack(3); n != 3 {
				t.Errorf("the log tells of %d locks given back, want the 3 that were left locked\n%s", n, s.logs.String())
			}
			if !strings.Contains(s.logs.String(), `Cairo: a task ended with a Cairo\\Sync\\Mutex locked, which was unlocked for it`) {
				t.Errorf("the log does not name the mutex:\n%s", s.logs.String())
			}
		})
	}
}

// What tasks do with locks inside one request, in every mode: a wait ends
// with the context it waits under and those behind it go on, a task
// releases what its parent took, waits are served in the order they came,
// the handler waits for its own task (on the thread's stack in classic
// mode), a Cond wakes one or all, and the classes refuse what has no
// meaning.
func TestLocksBetweenTheTasksOfARequest(t *testing.T) {
	want := map[string]string{
		"/timeout":   `["gave up","one","free 1"]`,
		"/handover":  `free 3`,
		"/order":     `["three","one"]`,
		"/stack":     `["task","handler","with","free"]`,
		"/cond":      `["worked","after signal","worked","worked","gave up, unlocked"]`,
		"/cond/late": `["first gave up","second did the job"]`,
		"/refused": `{"unlock":"LogicException","release":"LogicException","none":"InvalidArgumentException","many":"InvalidArgumentException",` +
			`"empty":"InvalidArgumentException","clone":"Error","serialize":"Exception","again":"LogicException"}`,
	}
	for _, mode := range tasksModes {
		t.Run(mode, func(t *testing.T) {
			s := syncServer(t, mode)
			for path, body := range want {
				if status, got := s.answer(t, path); status != 200 || got != body {
					t.Errorf("%s: %d %s, want %s\n%s", path, status, got, body, s.logs.String())
				}
			}
			if n := s.givenBack(0); n != 0 {
				t.Errorf("the log tells of %d locks given back, and every task released its own\n%s", n, s.logs.String())
			}
		})
	}
}

// A Once of the thread runs its function for the first of 20 requests that
// come together, and the others wait for it.
func TestOnceRunsItsFunctionOnce(t *testing.T) {
	s := syncServer(t, "fibers")
	if _, err := s.together(20, "/warm", "warmed 1"); err != nil {
		t.Fatal(err)
	}
}

// In a script the classes are what they are in a request.
func TestLocksInAScript(t *testing.T) {
	want := strings.Join([]string{
		`one at a time, in the order they came: in0 out0 in1 out1 in2 out2 in3 out3`,
		`three permits: at most 3 at a time, 3 free after`,
		`a task that ended with the lock: free again`,
		`a wait under a timeout: gave up`,
		`with(): thrown inside, and the lock is free`,
		`with() returns 42`,
		`once: ran 1 time, and a function that threw has run`,
		`signal(): 1 woke, broadcast(): 3`,
	}, "\n") + "\n"
	got := runCLI(t, cliRun{args: []string{"php", "testdata/sync/script.php"}})
	if got.status != 0 || got.stdout != want {
		t.Errorf("status %d, stdout:\n%s\nwant:\n%s\nstderr: %s", got.status, got.stdout, want, got.stderr)
	}
	if n := strings.Count(got.stderr, "Cairo: a task ended with"); n != 1 {
		t.Errorf("the log tells of %d locks given back, want the one that a task left locked:\n%s", n, got.stderr)
	}
}

// With no scheduler nothing else runs that could unlock: a lock that is
// free is taken, and a wait for one that is not is refused.
func TestLocksWithNoScheduler(t *testing.T) {
	const script = `use Cairo\Sync\{Mutex, Semaphore, Once};
$log = [];
$lock = new Mutex(); $lock->lock(); $log[] = $lock->tryLock() ? "twice" : "locked";
try { $lock->lock(); } catch (LogicException $e) { $log[] = "refused"; }
$lock->unlock(); $log[] = $lock->with(fn () => "with");
$permits = new Semaphore(2); $permits->acquire(2);
try { $permits->acquire(); } catch (LogicException $e) { $log[] = "refused"; }
$permits->release(2); $log[] = "free " . $permits->available();
$once = new Once(); $once->do(function () use (&$log) { $log[] = "once"; }); $once->do(function () use (&$log) { $log[] = "twice"; });
echo implode(", ", $log);`
	got := runCLI(t, cliRun{args: []string{"php", "-r", script}, env: []string{"CAIRO_SCHEDULER=off"}})
	if want := "locked, refused, with, refused, free 2, once"; got.status != 0 || got.stdout != want {
		t.Errorf("status %d, stdout %q, want %q, stderr %q", got.status, got.stdout, want, got.stderr)
	}
}

package test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// tasksModes are the concurrency modes examples/tasks is served in.
var tasksModes = []string{"fibers", "isolated", "classic"}

// tasksServer serves examples/tasks on one PHP thread in mode.
func tasksServer(t *testing.T, mode string) nonblockingServer {
	t.Helper()
	return serveOnOneThread(t, "../examples/tasks/server.php", "CAIRO_MODE="+mode)
}

// answer is the status and the body of path.
func (s nonblockingServer) answer(t *testing.T, path string) (int, string) {
	t.Helper()
	status, raw := body(t, "http://"+s.addr+path)
	return status, strings.TrimSpace(string(raw))
}

// failures is how often the log tells of a task that failed, once it tells
// of want.
func (s nonblockingServer) failures(want int) int {
	return s.lines("a task of go() failed", want)
}

// lines is how often the log has line. The log comes through a pipe, which
// the answer of the request that wrote a line can overtake: it waits for want
// of them, and more than that are counted as they are.
func (s nonblockingServer) lines(line string, want int) int {
	for end := time.Now().Add(5 * time.Second); strings.Count(s.logs.String(), line) < want && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	return strings.Count(s.logs.String(), line)
}

// go() starts a task and returns nothing: what the tasks found comes on a
// channel, a WaitGroup waits for them, and they run at the same time.
func TestTasksSendWhatTheyFoundOnAChannel(t *testing.T) {
	for _, mode := range tasksModes {
		t.Run(mode, func(t *testing.T) {
			s := tasksServer(t, mode)
			ids := make([]string, 20)
			want := make([]string, 20)
			for i := range ids {
				ids[i] = fmt.Sprint(i)
				want[i] = fmt.Sprint(i * 10)
			}
			want[0] = `"no product 0"` // the error a task expects is a value on the channel
			start := time.Now()
			status, got := s.answer(t, "/prices?ids="+strings.Join(ids, ","))
			if status != 200 || got != "["+strings.Join(want, ",")+"]" {
				t.Errorf("%d %s\n%s", status, got, s.logs.String())
			}
			// Each lookup takes 50 ms: one after another they are a second.
			if took := time.Since(start); took > 600*time.Millisecond {
				t.Errorf("20 lookups of 50 ms took %v: the tasks did not run together", took)
			}
			if status, got := s.answer(t, "/go?s=0.01"); status != 200 || got != "slept" {
				t.Errorf("/go: %d %s", status, got)
			}
			if n := s.failures(0); n != 0 {
				t.Errorf("the log tells of %d failed tasks, and none failed\n%s", n, s.logs.String())
			}
		})
	}
}

// 50 requests that each wait a second for a task, on one PHP thread, take
// about a second: the wait of a WaitGroup, of a Group and for a channel
// suspends its fiber alone.
func TestWaitingForATaskSuspendsOnlyItsFiber(t *testing.T) {
	s := tasksServer(t, "fibers")
	for path, want := range map[string]string{"/wait?s=1": "waited", "/go?s=1": "slept", "/group/limit?n=1&limit=1&s=1": `{"most":1}`} {
		took, err := s.together(50, path, want)
		if err != nil {
			t.Fatal(err)
		}
		if took > 3*time.Second {
			t.Errorf("%s: 50 requests that wait 1 s took %v on one thread", path, took)
		}
	}
}

// A Group takes the first exception of its tasks: the others are canceled,
// wait() throws it, and the request that waited goes on.
func TestAGroupFailsTogether(t *testing.T) {
	for _, mode := range tasksModes {
		t.Run(mode, func(t *testing.T) {
			s := tasksServer(t, mode)
			if status, got := s.answer(t, "/group?ids=1,2,3"); status != 200 || got != `{"sum":60}` {
				t.Errorf("a group whose tasks all end well: %d %s", status, got)
			}
			if status, got := s.answer(t, "/group?ids=1,0,3"); status != 422 || got != `{"failed":"no product 0","canceled":2}` {
				t.Errorf("a group with a task that fails: %d %s", status, got)
			}
			if status, got := s.answer(t, "/group/limit?n=6&limit=2"); status != 200 || got != `{"most":2}` {
				t.Errorf("a group with a limit: %d %s", status, got)
			}
			if n := s.failures(0); n != 0 {
				t.Errorf("the log tells of %d failed tasks, and the group took the one\n%s", n, s.logs.String())
			}
		})
	}
}

// An exception that leaves a task ends its request: the wait the request is
// in throws Context\TaskFailed, uncaught that is a 500, and the log has the
// task's exception once. The other requests of the thread see nothing of it.
func TestAnExceptionThatLeavesATaskEndsItsRequest(t *testing.T) {
	for _, mode := range tasksModes {
		t.Run(mode, func(t *testing.T) {
			s := tasksServer(t, mode)
			var beside sync.WaitGroup
			beside.Add(1)
			go func() {
				defer beside.Done()
				if _, err := s.fetch("/wait?s=0.3"); err != nil {
					t.Errorf("a request beside the one whose task failed: %v", err)
				}
			}()
			for i, path := range []string{"/fail/twice", "/fail", "/fail/at-wait", "/fail/last", "/fail/beside", "/fail/internal"} {
				if status, got := s.answer(t, path); status != 500 || got != "Internal Server Error" {
					t.Errorf("%s: %d %s", path, status, got)
				}
				if n := s.failures(i + 1); n != i+1 {
					t.Errorf("after %s the log tells of %d failed tasks, want %d\n%s", path, n, i+1, s.logs.String())
				}
			}
			beside.Wait()
			log := s.logs.String()
			if strings.Contains(log, "TaskFailed") {
				t.Errorf("the log has the request's exception beside the task's own:\n%s", log)
			}
			for _, want := range []string{"DomainException: the stock service is gone", "LogicException: negative WaitGroup counter", "a task of go() failed (strrev): ArgumentCountError"} {
				if !strings.Contains(log, want) {
					t.Errorf("the log has no %q:\n%s", want, log)
				}
			}
			if _, err := s.fetch("/wait?s=0.01"); err != nil {
				t.Errorf("the request after: %v", err)
			}
		})
	}
}

// A handler can catch the failure and still answer. Every later wait of the
// request throws it again, a connect too, and cleanup under withoutCancel()
// waits as ever.
func TestAHandlerCanCatchATasksFailure(t *testing.T) {
	for _, mode := range tasksModes {
		t.Run(mode, func(t *testing.T) {
			s := tasksServer(t, mode)
			// In classic mode PHP's own functions wait with the thread, as
			// under PHP-FPM: only Cairo's waits are told.
			connect := "the same failure"
			if mode == "classic" {
				connect = "waited"
			}
			want := `{"cause":"DomainException","message":"the stock service is gone","sleep":"the same failure","connect":"` + connect + `","cleanup":"waited"}`
			if status, got := s.answer(t, "/fail/caught"); status != 502 || got != want {
				t.Errorf("%d %s\nwant %s\n%s", status, got, want, s.logs.String())
			}
		})
	}
}

// What is no failure of the request: a task that ends with its own context,
// a task under withoutCancel(), which ends that context, and a task that
// still ran when its request was answered. The last two are in the log.
func TestATaskThatEndsNoRequest(t *testing.T) {
	for _, mode := range tasksModes {
		t.Run(mode, func(t *testing.T) {
			s := tasksServer(t, mode)
			if status, got := s.answer(t, "/canceled"); status != 200 || got != "the request goes on" {
				t.Errorf("/canceled: %d %s", status, got)
			}
			if n := s.failures(0); n != 0 {
				t.Errorf("a task that was canceled is in the log as failed\n%s", s.logs.String())
			}
			if status, got := s.answer(t, "/fail/detached"); status != 200 || got != "under withoutCancel(): told, and the request goes on" {
				t.Errorf("/fail/detached: %d %s", status, got)
			}
			s.logged(t, "DomainException: the stock service is gone")
			if status, got := s.answer(t, "/fail/late"); status != 200 || got != "answered first" {
				t.Errorf("/fail/late: %d %s", status, got)
			}
			s.logged(t, "DomainException: too late to tell anyone")
			if resp, err := http.Get("http://" + s.addr + "/wait?s=0.01"); err != nil || resp.StatusCode != 200 {
				t.Errorf("the request after: %v %v", resp, err)
			} else {
				resp.Body.Close()
			}
		})
	}
}

// In a script go(), the two groups and a task's failure are what they are
// in a request, and the script's own context is the one that ends.
func TestTasksInAScript(t *testing.T) {
	want := strings.Join([]string{
		`50 tasks that sleep: sum 1225, together`,
		`the task runs until its first wait, go() returned, the task goes on`,
		`add() and done(): waited, and a wait with nothing to wait for returns`,
		`one done() too many: negative WaitGroup counter`,
		`three fibers in wait(): 3 woken`,
		`group: boom, and the others were canceled`,
		`the group's context: Cairo\Context\Canceled`,
		`a limit of 2: at most 2 at a time`,
		`ValueError: Group::limit() needs at least 1`,
		`LogicException: Group::limit() must be called before the group starts a task`,
		`a canceled task: the script goes on`,
		`under withoutCancel(): its own waits throw (apart)`,
		`and the script goes on`,
		`in a wait: Cairo\Context\TaskFailed (a task failed: lost), caused by DomainException`,
		`a task beside it: told at once`,
		`the next wait throws it again`,
		`and so does the wait() of a group whose task failed, with nothing to wait for`,
		`cleanup under withoutCancel() can wait`,
	}, "\n") + "\n"
	got := runCLI(t, cliRun{args: []string{"php", "testdata/tasks/script.php"}})
	if got.status != 0 || got.stdout != want {
		t.Errorf("status %d, stdout:\n%s\nwant:\n%s\nstderr: %s", got.status, got.stdout, want, got.stderr)
	}
	if n := strings.Count(got.stderr, "a task of go() failed"); n != 2 || !strings.Contains(got.stderr, "DomainException: lost") {
		t.Errorf("the log tells of %d failed tasks, want the two that let an exception out:\n%s", n, got.stderr)
	}
}

// With no scheduler a task runs in place, and what it throws leaves go(),
// or is its group's.
func TestTasksWithNoScheduler(t *testing.T) {
	const script = `use function Cairo\go; use Cairo\Sync\{WaitGroup, Group};
$log = [];
go(function (string $how) use (&$log) { $log[] = "ran $how"; }, "in place");
$log[] = "go() returned";
$wg = new WaitGroup(); $wg->go(function () use (&$log) { $log[] = "counted"; }); $wg->wait();
$group = new Group(); $group->go(function () { throw new RuntimeException("kept"); });
try { $group->wait(); } catch (RuntimeException $e) { $log[] = "group: " . $e->getMessage(); }
try { go(function () { throw new RuntimeException("thrown from go()"); }); } catch (RuntimeException $e) { $log[] = $e->getMessage(); }
echo implode(", ", $log);`
	got := runCLI(t, cliRun{args: []string{"php", "-r", script}, env: []string{"CAIRO_SCHEDULER=off"}})
	if want := "ran in place, go() returned, counted, group: kept, thrown from go()"; got.status != 0 || got.stdout != want {
		t.Errorf("status %d, stdout %q, want %q, stderr %q", got.status, got.stdout, want, got.stderr)
	}
}

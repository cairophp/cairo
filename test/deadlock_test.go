package test

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

const deadlockApp = "testdata/deadlock/server.php"

const deadlocked = `Cairo\Context\Deadlock: all tasks of the request are asleep, and nothing can wake them`

// stuckRequests are the routes under /stuck/ of the app, with what the log
// names of each: the calls that its tasks sleep in.
var stuckRequests = map[string][]string{
	"recv":      {`Cairo\Channel->recv() at `},
	"send":      {`Cairo\Channel->send() at `},
	"foreach":   {`foreach over a Cairo\Channel at `},
	"waitgroup": {`Cairo\Sync\WaitGroup->wait() at `},
	"group":     {`Cairo\Sync\Group->wait() at `, `(2 tasks)`},
	"locks":     {`Cairo\Sync\WaitGroup->wait() at `, `Cairo\Sync\Mutex->lock() at `, `(2 tasks)`},
	"relock":    {`Cairo\Sync\Mutex->lock() at `},
	"semaphore": {`Cairo\Sync\Semaphore->acquire() at `},
	"select":    {`Cairo\select() at `},
	"await":     {`Cairo\await() at `, `Cairo\Channel->recv() at `},
	"all":       {`Cairo\await() at `, `Cairo\Channel->recv() at `},
	// No task of these waits for anything but the end of another.
	"await-itself":    {`Cairo\await() at `, `, Cairo\await() at `},
	"await-in-a-ring": {`Cairo\await() at `, `(3 tasks)`},
	"scope":           {`Cairo\Channel->recv() at `},
	"value":           {`Cairo\Channel->recv() at `},
	"object":          {`Cairo\Sync\WaitGroup->wait() at `, `(50 tasks)`},
	"generator":       {`Cairo\Channel->recv() at `},
	// The function that includes the file and the file have one set of variables.
	"include":                {`Cairo\Channel->recv() at `, `wait.php:3`},
	"include-in-include":     {`Cairo\Channel->recv() at `, `wait.php:3`},
	"include-in-a-generator": {`Cairo\Channel->recv() at `, `wait.php:3`},
	"eval":                   {`Cairo\Channel->recv() at `},
}

// deadlocks is the log's lines about a deadlock of the request to path.
func (s nonblockingServer) deadlocks(path string) []string {
	var found []string
	for line := range strings.Lines(strings.ReplaceAll(s.logs.String(), `\\`, `\`)) {
		if strings.Contains(line, "cairo: deadlock: all tasks of "+path+" are asleep") {
			found = append(found, line)
		}
	}
	return found
}

// wantDeadlock asks for a request that nothing can wake: its wait throws,
// long before the request's deadline would end it, and the log says once
// where its tasks slept.
func (s nonblockingServer) wantDeadlock(t *testing.T, name string, calls []string) {
	path := "/stuck/" + name
	start := time.Now()
	if status, got := s.answer(t, path); status != 200 || got != deadlocked {
		t.Errorf("%s: %d %q, want %q", path, status, got, deadlocked)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("%s took %v", path, took)
	}
	s.lines("tasks of GET "+path+" are", 1)
	found := s.deadlocks("GET " + path)
	if len(found) != 1 {
		t.Errorf("%s: %d lines in the log, want 1\n%s", path, len(found), s.logs.String())
		return
	}
	for _, call := range calls {
		if !strings.Contains(found[0], call) {
			t.Errorf("%s: the log does not name %s: %s", path, call, found[0])
		}
	}
}

// A request whose tasks all wait for one another is ended with an error, in
// each way they can, all of these at once on one PHP thread.
func TestDeadlockIsReported(t *testing.T) {
	s := serveOnOneThread(t, deadlockApp)
	var all sync.WaitGroup
	for name, calls := range stuckRequests {
		all.Go(func() { s.wantDeadlock(t, name, calls) })
	}
	all.Go(func() {
		if status, got := s.answer(t, "/stuck-uncaught"); status != 500 || strings.Contains(got, "asleep") {
			t.Errorf("a deadlock that nobody caught: %d %q", status, got)
		}
	})
	all.Go(func() {
		if status, got := s.answer(t, "/stuck-later"); status != 200 || got != "answered" {
			t.Errorf("the task sleeps after the answer: %d %q", status, got)
		}
	})
	all.Wait()
	if n := s.lines("all tasks of a request are asleep", 1); n != 1 {
		t.Errorf("%d lines about the task that outlived its request, want 1\n%s", n, s.logs.String())
	}
	if n := s.lines("cairo: deadlock:", len(stuckRequests)+2); n != len(stuckRequests)+2 {
		t.Errorf("%d deadlocks in the log, want %d\n%s", n, len(stuckRequests)+2, s.logs.String())
	}
	if strings.Contains(s.logs.String(), `cairo: Cairo\\Context\\Deadlock: `) {
		t.Errorf("a deadlock is logged once, and not as an exception too\n%s", s.logs.String())
	}
}

// In isolated mode a thread has one request, and the tasks of that one.
func TestDeadlockInIsolatedMode(t *testing.T) {
	example := tasksServer(t, "isolated")
	if status, got := example.answer(t, "/stuck"); status != 500 {
		t.Errorf("the example: %d %q", status, got)
	}
	if n := example.lines("all tasks of GET /stuck are asleep", 1); n != 1 {
		t.Errorf("the example: %d lines in the log, want 1\n%s", n, example.logs.String())
	}
	s := serveOnOneThread(t, deadlockApp, "CAIRO_MODE=isolated")
	for _, name := range []string{"recv", "locks", "await"} {
		s.wantDeadlock(t, name, stuckRequests[name])
	}
}

// The app's class loaders are not asked for what ends a stuck request: one
// that throws or exits would end the thread, and every request on it.
func TestDeadlockBesideAnAppsClassLoader(t *testing.T) {
	for _, loader := range []string{"throw", "exit"} {
		t.Run(loader, func(t *testing.T) {
			s := serveOnOneThread(t, deadlockApp, "CAIRO_LOADER="+loader)
			s.wantDeadlock(t, "recv", stuckRequests["recv"])
			if strings.Contains(s.logs.String(), "php thread stopped") {
				t.Errorf("the thread was replaced:\n%s", s.logs.String())
			}
		})
	}
}

// A request that something can still wake waits on: another request that has
// what it waits for, a limit of its own, a task that sleeps.
func TestDeadlockIsNotReportedWhereSomethingCanWake(t *testing.T) {
	s := serveOnOneThread(t, deadlockApp)
	var all sync.WaitGroup
	for path, want := range map[string]string{
		"/waits/static":       `"sent by another request"`,
		"/waits/kept-context": `"sent by another request"`,
		"/waits/canceled":     `"canceled"`,
		"/waits/timeout":      `"timeout"`,
		"/waits/select":       `null`,
		"/waits/sleeper":      `"late"`,
		"/waits/task":         `"the task of another request"`,
		"/waits/other-task":   `"the task of another request"`,

		"/waits/include":            `"sent by another request"`,
		"/waits/include-in-include": `"sent by another request"`,
		"/waits/template":           `"<p>sent by another request<\/p>"`,
		"/waits/eval":               `"sent by another request"`,
		"/waits/lock":               `"unlocked"`,
		"/waits/lock-holder":        `"held it"`,
	} {
		all.Go(func() {
			if status, got := s.answer(t, path); status != 200 || got != want {
				t.Errorf("%s: %d %q, want %q", path, status, got, want)
			}
		})
	}
	for _, path := range []string{"/unseen/done", "/unseen/cond", "/unseen/named"} {
		all.Go(func() {
			client := http.Client{Timeout: 4 * time.Second}
			if resp, err := client.Get("http://" + s.addr + path); err == nil {
				resp.Body.Close()
				t.Errorf("%s was answered with %d", path, resp.StatusCode)
			}
		})
	}
	time.Sleep(4 * time.Second) // two looks at each request at least
	if status, got := s.answer(t, "/wake"); status != 200 {
		t.Errorf("/wake: %d %s", status, got)
	}
	all.Wait()
	if strings.Contains(s.logs.String(), "cairo: deadlock:") {
		t.Errorf("reported where something could wake the request:\n%s", s.logs.String())
	}
}

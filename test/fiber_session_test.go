package test

// PHP's sessions where a thread's requests run side by side: each request
// has its own, and one visitor's requests wait for each other without
// holding the thread.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// serveFiberSessions serves testdata/fiber-sessions with the sessions in a
// directory of the test's, which is returned.
func serveFiberSessions(t *testing.T, threads int, ini string, env ...string) (*program, string) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "php.ini")
	if err := os.WriteFile(file, []byte("session.save_path = \""+dir+"\"\n"+ini), 0o644); err != nil {
		t.Fatal(err)
	}
	return serveProgram(t, "", []string{"--threads", fmt.Sprint(threads), "testdata/fiber-sessions/server.php"},
		append(env, "CAIRO_PHP_INI="+file)...), dir
}

// visit asks for path as the visitor with the session id, and returns the
// status, the body and the session id that the answer sets.
func (p *program) visit(ctx context.Context, id, path string) (status int, body, set string, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+p.addr+path, nil)
	if err != nil {
		return 0, "", "", err
	}
	if id != "" {
		req.AddCookie(&http.Cookie{Name: "PHPSESSID", Value: id})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", "", err
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	for _, c := range resp.Cookies() {
		if c.Name == "PHPSESSID" {
			set = c.Value
		}
	}
	return resp.StatusCode, strings.TrimSuffix(string(text), "\n"), set, err
}

func (p *program) wantVisit(id, path string, status int, want string) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if got, body, _, err := p.visit(ctx, id, path); err != nil || got != status || body != want {
		p.t.Fatalf("GET %s as %q: %d %q (%v), want %d %q\n%s", path, id, got, body, err, status, want, p.logs.String())
	}
}

// newSession starts one, and its visit counts 1.
func (p *program) newSession() string {
	p.t.Helper()
	status, body, id, err := p.visit(context.Background(), "", "/visit")
	if err != nil || status != 200 || id == "" || body != id+" 1" {
		p.t.Fatalf("a new session: %d %q with cookie %q (%v)\n%s", status, body, id, err, p.logs.String())
	}
	return id
}

// holdSession asks for the second page of a new session, which holds it for so
// long, and returns once the page has it: on a busy machine that is no fixed
// time. The pages are counted from the first, whose line of the log can still
// be on its way when its answer is here.
func (p *program) holdSession(wg *sync.WaitGroup, id string, long time.Duration) {
	p.t.Helper()
	wg.Go(func() { p.wantVisit(id, fmt.Sprintf("/visit?ms=%d", long.Milliseconds()), 200, id+" 2") })
	waitUntil(p.t, "the page that holds the session", func() bool { return p.counted(id) >= 2 })
}

// counted is how many pages have had the session.
func (p *program) counted(id string) int { return strings.Count(p.logs.String(), "counted "+id) }

// eachWay runs test on the program's own thread, on a request thread, and
// with a save handler of the app's that goes on to PHP's.
func eachWay(t *testing.T, ini string, test func(t *testing.T, p *program, dir string), env ...string) {
	for _, c := range []struct {
		name    string
		threads int
		env     []string
	}{{"one thread", 1, nil}, {"two threads", 2, nil}, {"a save handler", 1, []string{"TURNED=1"}}, {"a save handler, two threads", 2, []string{"TURNED=1"}}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p, dir := serveFiberSessions(t, c.threads, ini, append(c.env, env...)...)
			test(t, p, dir)
			if logs := p.logs.String(); strings.Contains(logs, "Warning") || strings.Contains(logs, "Deprecated") {
				t.Error(logs)
			}
		})
	}
}

// 50 visitors at once on one thread, each of whose requests holds its
// session for a second, while the visitors' other requests wait for it.
func TestSessionsSideBySide(t *testing.T) {
	eachWay(t, "", func(t *testing.T, p *program, _ string) {
		const visitors = 50
		ids := make([]string, visitors)
		for i := range ids {
			ids[i] = p.newSession()
		}
		start := time.Now()
		var wg sync.WaitGroup
		errs := make(chan string, visitors)
		for _, id := range ids {
			wg.Go(func() {
				status, body, _, err := p.visit(context.Background(), id, "/visit?ms=1000")
				if err != nil || status != 200 || body != id+" 2" {
					errs <- fmt.Sprintf("%s got %d %q (%v)", id, status, body, err)
				}
			})
		}
		wg.Wait()
		close(errs)
		for e := range errs {
			t.Error(e)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%d visitors whose pages wait 1 s took %v", visitors, took)
		}
		for _, id := range ids {
			p.wantVisit(id, "/visit", 200, id+" 3")
		}
	})
}

// One visitor's requests at once come one after another, each with what the
// one before wrote, and meanwhile the thread serves everybody else.
func TestOneVisitorsRequestsWaitForTheSession(t *testing.T) {
	eachWay(t, "", func(t *testing.T, p *program, _ string) {
		id := p.newSession()
		seen := make([]bool, 7)
		var mu sync.Mutex
		var wg sync.WaitGroup
		for range 5 {
			wg.Go(func() {
				var n int
				_, body, _, err := p.visit(context.Background(), id, "/visit?ms=400")
				if _, scan := fmt.Sscanf(body, id+" %d", &n); scan != nil || err != nil || n < 2 || n > 6 {
					t.Errorf("%q (%v)", body, err)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				if seen[n] {
					t.Errorf("two requests were number %d", n)
				}
				seen[n] = true
			})
		}
		waitUntil(t, "the first of them", func() bool { return p.counted(id) > 1 })
		start := time.Now()
		p.wantVisit("", "/plain", 200, "plain")
		if took := time.Since(start); took > 300*time.Millisecond {
			t.Errorf("a page with no session took %v beside requests that wait for theirs", took)
		}
		wg.Wait()
		p.wantVisit(id, "/visit", 200, id+" 7")
	})
}

// Nothing that a request does with its session is another request's: not
// beside it, not after it.
func TestSessionLeavesNothingToOthers(t *testing.T) {
	eachWay(t, "", func(t *testing.T, p *program, _ string) {
		_, clean, _, err := p.visit(context.Background(), "", "/clean")
		if want := `[null,"",true,"PHPSESSID",0,"files","nocache","1440"]`; err != nil || clean != want {
			t.Fatalf("before any session: %s (%v), want %s", clean, err, want)
		}
		id := p.newSession()
		var wg sync.WaitGroup
		for path, want := range map[string]string{
			"/settings":     `["OTHER",77,"99","public"]`,
			"/unstarted":    `{"secret":"x"}`,
			"/unset":        `["gone"]`,
			"/visit?ms=300": id + " 2",
		} {
			wg.Go(func() {
				status, body, _, err := p.visit(context.Background(), id, path)
				if err != nil || status != 200 || body != want {
					t.Errorf("%s: %d %s (%v), want %s", path, status, body, err, want)
				}
			})
		}
		for range 10 {
			time.Sleep(20 * time.Millisecond)
			p.wantVisit(id, "/clean", 200, clean)
		}
		wg.Wait()
		p.wantVisit(id, "/clean", 200, clean)
		p.wantVisit(id, "/visit", 200, id+" 3")
	})
}

// A save handler that a request sets is for that request.
func TestSaveHandlerOfOneRequest(t *testing.T) {
	p, dir := serveFiberSessions(t, 1, "")
	plain := p.newSession()
	_, body, turned, err := p.visit(context.Background(), "", "/turned")
	if err != nil || body != turned+" 1" {
		t.Fatalf("%q with cookie %q (%v)", body, turned, err)
	}
	for n := 2; n <= 4; n++ {
		var wg sync.WaitGroup
		wg.Go(func() { p.wantVisit(turned, "/turned?ms=100", 200, fmt.Sprintf("%s %d", turned, n)) })
		wg.Go(func() { p.wantVisit(plain, "/visit?ms=100", 200, fmt.Sprintf("%s %d", plain, n)) })
		wg.Wait()
	}
	for id, want := range map[string]string{plain: "n|i:4;", turned: ";4:i|n"} {
		if got, err := os.ReadFile(filepath.Join(dir, "sess_"+id)); err != nil || string(got) != want {
			t.Errorf("the session's file holds %q (%v), want %q", got, err, want)
		}
	}
}

// The example's page in every mode.
func TestPlainPHPCountsVisits(t *testing.T) {
	eachPlainMode(t, func(p *program, _ bool) {
		_, body, id, err := p.visit(context.Background(), "", "/visits")
		if err != nil || id == "" || body != "Visit 1" {
			t.Fatalf("%q with cookie %q (%v)", body, id, err)
		}
		p.wantVisit(id, "/visits", 200, "Visit 2")
	})
}

// A request that gives up its wait for the session has none: it writes
// nothing, and the lock goes to the next in line.
func TestRequestThatLeavesTheSessionsLine(t *testing.T) {
	eachWay(t, "", func(t *testing.T, p *program, _ string) {
		id := p.newSession()
		var wg sync.WaitGroup
		p.holdSession(&wg, id, time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		if _, _, _, err := p.visit(ctx, id, "/visit"); err == nil {
			t.Error("a request got the session that another one held")
		}
		if slices.Contains(p.cmd.Env, "TURNED=1") { // the file is open for the request that has it, and for no other
			waitUntil(t, "a request that gave up with no hand on the session's file", func() bool {
				return strings.Contains(p.logs.String(), "gave up, open: 1")
			})
		}
		for i := range 5 { // stopped at their deadlines of 3 s, one after another: the lock goes on just before the next one's
			time.Sleep(time.Duration(i) * time.Millisecond)
			wg.Go(func() {
				if status, body, _, err := p.visit(context.Background(), id, "/visit?ms=2900"); err != nil || status != 200 && status != 504 {
					t.Errorf("%d %q (%v)", status, body, err)
				}
			})
		}
		wg.Wait()
		start := time.Now()
		var n int
		_, body, _, err := p.visit(context.Background(), id, "/visit")
		if _, scan := fmt.Sscanf(body, id+" %d", &n); scan != nil || err != nil {
			t.Errorf("after the requests that gave up: %q (%v)", body, err)
		}
		if took := time.Since(start); took > time.Second {
			t.Errorf("the session was still locked for %v", took)
		}
		waitUntil(t, fmt.Sprintf("%d requests that had the session", n), func() bool { return p.counted(id) >= n })
		if had := p.counted(id); had != n {
			t.Errorf("the session counts %d requests, and %d had it", n, had)
		}
	}, "DEADLINE=3")
}

// A task that waits for its request's session when the request ends gets
// none, also when it goes on after the request.
func TestTaskGetsNoSessionAfterItsRequest(t *testing.T) {
	eachWay(t, "", func(t *testing.T, p *program, _ string) {
		for path, want := range map[string]string{
			"/late":      `late: Cairo\\Context\\Canceled, context canceled, open: false`,
			"/late?on=1": "late: Error, session_start(): the request has ended, open: false",
		} {
			id := p.newSession()
			var wg sync.WaitGroup
			p.holdSession(&wg, id, time.Second)
			p.wantVisit(id, path, 200, "late")
			wg.Wait()
			waitUntil(t, want, func() bool { return strings.Contains(p.logs.String(), want) })
			p.wantVisit(id, "/visit", 200, id+" 3")
			if strings.Contains(p.logs.String(), "late: started") {
				t.Error(p.logs.String())
			}
		}
	})
}

// One request has one session: a second task's call while the first waits
// inside the module is refused, and the first one's goes on.
func TestTwoTasksInTheSessionAtOnce(t *testing.T) {
	eachWay(t, "", func(t *testing.T, p *program, _ string) {
		id := p.newSession()
		var wg sync.WaitGroup
		p.holdSession(&wg, id, time.Second)
		_, body, _, err := p.visit(context.Background(), id, "/two")
		if want := `["Another task of this request is in the middle of one of PHP's session functions`; err != nil || !strings.HasPrefix(body, want) || !strings.HasSuffix(body, ",true,true]") {
			t.Errorf("%s (%v)", body, err)
		}
		wg.Wait()
		p.wantVisit(id, "/visit", 200, id+" 3")
	})
}

// However a handler ends, its session is written, once more after the answer
// too, and a session can be renewed and destroyed.
func TestSessionIsWrittenHoweverTheHandlerEnds(t *testing.T) {
	eachWay(t, "", func(t *testing.T, p *program, dir string) {
		id := p.newSession()
		p.wantVisit(id, "/thrown", 500, "Internal Server Error")
		p.wantVisit(id, "/visit", 200, id+" 51")
		p.wantVisit(id, "/exit", 200, "bye")
		p.wantVisit(id, "/visit", 200, id+" 61")
		p.wantVisit(id, "/after", 200, id)
		p.wantVisit(id, "/visit", 200, id+" 21")
		_, body, renewed, err := p.visit(context.Background(), id, "/renew")
		if want := fmt.Sprintf(`["%s","%s",21]`, id, renewed); err != nil || renewed == "" || renewed == id || body != want {
			t.Fatalf("%s with cookie %q (%v), want %s", body, renewed, err, want)
		}
		p.wantVisit(renewed, "/visit", 200, renewed+" 22")
		p.wantVisit(renewed, "/destroy", 200, "true")
		if left, _ := filepath.Glob(filepath.Join(dir, "sess_*")); len(left) != 0 {
			t.Errorf("files left: %v", left)
		}
	})
}

// session.auto_start of php.ini starts each request's.
func TestSessionAutoStartInFiberMode(t *testing.T) {
	eachWay(t, "session.auto_start = 1\n", func(t *testing.T, p *program, _ string) {
		_, body, id, err := p.visit(context.Background(), "", "/unstarted")
		if err != nil || id == "" || body != `{"secret":"x"}` {
			t.Fatalf("%s with cookie %q (%v)", body, id, err)
		}
		_, body, _, err = p.visit(context.Background(), id, "/clean")
		if want := `[{"secret":"x"},"` + id + `",false,"PHPSESSID",`; err != nil || !strings.HasPrefix(body, want) {
			t.Fatalf("%s (%v), want %s...", body, err, want)
		}
	})
}

// A fatal error ends the thread's PHP request with every session that is
// open there: their locks are given back, and the one that failed is
// written, as under PHP-FPM.
func TestFatalErrorGivesTheSessionsBack(t *testing.T) {
	for _, env := range []string{"TURNED=", "TURNED=1"} {
		t.Run(env, func(t *testing.T) {
			t.Parallel()
			p, _ := serveFiberSessions(t, 2, "", env)
			others := []string{p.newSession(), p.newSession(), p.newSession(), p.newSession()}
			var wg sync.WaitGroup
			for _, id := range others {
				wg.Go(func() { // on the thread that dies or on the other one
					if _, _, _, err := p.visit(context.Background(), id, "/visit?ms=500"); err != nil {
						t.Error(err)
					}
				})
			}
			broken := []string{p.newSession(), p.newSession()}
			for _, id := range broken {
				wg.Go(func() {
					if status, _, _, err := p.visit(context.Background(), id, "/broken"); err != nil || status != 500 {
						t.Errorf("the fatal error answered %d (%v)", status, err)
					}
				})
			}
			wg.Wait()
			start := time.Now()
			for _, id := range append(others, broken...) {
				if status, body, _, err := p.visit(context.Background(), id, "/visit"); err != nil || status != 200 || !strings.HasPrefix(body, id+" ") {
					t.Errorf("%d %q (%v)", status, body, err)
				}
			}
			if took := time.Since(start); took > time.Second {
				t.Errorf("the sessions were locked for %v after the fatal error", took)
			}
		})
	}
}

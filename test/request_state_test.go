package test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// serveRequestState serves examples/request-state on one PHP thread, with
// PHP's sessions in a directory of the test's and the php.ini lines given.
func serveRequestState(t *testing.T, ini string, env ...string) nonblockingServer {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "php.ini")
	if err := os.WriteFile(file, []byte("session.save_path = \""+dir+"\"\n"+ini), 0o644); err != nil {
		t.Fatal(err)
	}
	return serveOnOneThread(t, "../examples/request-state/server.php", append(env, "CAIRO_PHP_INI="+file)...)
}

// visitor is a browser of its own: it keeps the cookies it is sent.
type visitor struct {
	t      *testing.T
	s      nonblockingServer
	client *http.Client
}

func newVisitor(t *testing.T, s nonblockingServer) visitor {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return visitor{t, s, &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

// get returns the body of path, which must answer 200, and the session
// cookie that the answer set ("" for none).
func (v visitor) get(path string) (body, cookie string) {
	v.t.Helper()
	resp, err := v.client.Get("http://" + v.s.addr + path)
	if err != nil {
		v.t.Fatalf("GET %s: %v\n%s", path, err, v.s.logs.String())
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		v.t.Fatalf("GET %s: status %d: %s\n%s", path, resp.StatusCode, b, v.s.logs.String())
	}
	for _, c := range resp.Cookies() {
		if c.Name == "PHPSESSID" {
			cookie = c.Value
		}
	}
	return string(b), cookie
}

// PHP's session is each visitor's own in isolated mode, where one PHP
// request serves every request of the thread: a visitor with no cookie
// gets a session of their own, not the one of the visitor before, whether
// the handler starts it, php.ini does, or nothing does.
func TestSessionsAreEachVisitorsOwn(t *testing.T) {
	for name, c := range map[string]struct {
		ini, env string
		me       string // the route that reads the session
		store    string // what /store answers after the logins: the save handler and its sessions
	}{
		"session_start()":                            {"", "", "/me", "files 0"},
		"session.auto_start":                         {"session.auto_start = 1\n", "", "/peek", "files 0"},
		"a save handler of server.php":               {"", "SESSIONS=memory", "/me", "user 3"},
		"a save handler that the first request sets": {"", "SESSIONS=lazy", "/me", "user 3"},
	} {
		t.Run(name, func(t *testing.T) {
			s := serveRequestState(t, c.ini, c.env)
			alice, bob, stranger := newVisitor(t, s), newVisitor(t, s), newVisitor(t, s)
			login := "/login?as="
			if c.me == "/peek" {
				login = "/peek?as="
			}
			_, aliceID := alice.get(login + "alice")
			if aliceID == "" {
				t.Fatalf("the login set no session cookie\n%s", s.logs.String())
			}
			if body, id := stranger.get(c.me); body != "nobody" || id == aliceID {
				t.Fatalf("a visitor with no cookie is %q with session %q (alice has %q), want nobody with one of their own", body, id, aliceID)
			}
			if body, _ := newVisitor(t, s).get("/peek"); body != "nobody" && c.me != "/peek" {
				t.Fatalf("$_SESSION with no session started holds %q, want nothing", body)
			}
			if _, id := bob.get(login + "bob"); id == "" || id == aliceID {
				t.Fatalf("bob's session is %q, alice's %q", id, aliceID)
			}
			for range 2 {
				if body, _ := alice.get(c.me); body != "alice" {
					t.Fatalf("alice is %q after bob's login, want alice", body)
				}
				if body, _ := bob.get(c.me); body != "bob" {
					t.Fatalf("bob is %q, want bob", body)
				}
			}
			if body, _ := newVisitor(t, s).get("/store"); body != c.store {
				t.Fatalf("/store answers %q, want %q (the save handler, and how many sessions server.php's holds)", body, c.store)
			}
		})
	}
}

// Where a thread's requests run side by side there is no session of one
// request: session_start() says so, and names the mode that has one.
func TestSessionStartThrowsInFiberMode(t *testing.T) {
	s := serveRequestState(t, "", "CAIRO_MODE=fibers")
	resp, err := http.Get("http://" + s.addr + "/me")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 500 || resp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("status %d with cookie %q, want 500 and none", resp.StatusCode, resp.Header.Get("Set-Cookie"))
	}
	// The line is written before the answer, but it reaches the test through
	// a pipe: the answer can be here first.
	waitUntil(t, "the log names isolated mode", func() bool {
		return strings.Contains(s.logs.String(), "concurrency('isolated')")
	})
}

// A seed that a request gives mt_rand() is gone for the next request of an
// isolated thread, as PHP forgets it between two requests.
func TestRandomSeedEndsWithTheRequest(t *testing.T) {
	s := serveRequestState(t, "")
	draw := func(query string) (draws []int) {
		t.Helper()
		body, err := s.fetch("/draw" + query)
		if err != nil {
			t.Fatal(err)
		}
		decode(t, body, &draws)
		return draws
	}
	seeded := draw("?seed=42&n=4")
	for range 2 {
		if after := draw(""); reflect.DeepEqual(after, seeded[2:]) || reflect.DeepEqual(after, seeded[:2]) {
			t.Fatalf("mt_rand() drew %v, which is the sequence of the seed another request set (%v)", after, seeded)
		}
		if again := draw("?seed=42"); !reflect.DeepEqual(again, seeded[:2]) {
			t.Fatalf("a seeded request drew %v, want %v", again, seeded[:2])
		}
	}
}

// set_time_limit() arms no timer where the PHP request is the thread's: it
// would go off in a later request and end the thread. It returns false, and
// the thread serves on.
func TestTimeLimitIsNotTheThreads(t *testing.T) {
	for _, mode := range []string{"isolated", "fibers"} {
		t.Run(mode, func(t *testing.T) {
			s := serveRequestState(t, "", "CAIRO_MODE="+mode)
			if body, err := s.fetch("/limit"); err != nil || body != "false" {
				t.Fatalf("set_time_limit(1) answered %q (%v), want false", body, err)
			}
			for range 2 {
				if body, err := s.fetch("/spin?ms=800"); err != nil || body != "spun" {
					t.Fatalf("a request after set_time_limit(1) got %q, %v", body, err)
				}
			}
		})
	}
}

// In isolated mode what a request deferred is still that request's when it
// runs: the thread takes the next request, with its superglobals, only
// once the deferred work is done, also when that work waits.
func TestIsolatedDeferredRunsBeforeTheNextRequest(t *testing.T) {
	s := serveRequestState(t, "")
	for _, who := range []string{"a", "b", "c"} {
		// One after the other, each while the one before is in its
		// deferred wait.
		if body, err := s.fetch("/deferred?who=" + who); err != nil || body != "answered "+who {
			t.Fatalf("got %q, %v", body, err)
		}
	}
	body, err := s.fetch("/trace")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	decode(t, body, &lines)
	if want := []string{"a sees a", "b sees b", "c sees c"}; !reflect.DeepEqual(lines, want) {
		t.Fatalf("deferred callbacks saw %v, want %v", lines, want)
	}
}

// In fiber mode 20 requests on ONE PHP thread each open an output buffer,
// echo into it, wait 200 ms while the others run, and close it: each gets
// its own page, they still run side by side, and a buffer that a request
// left open is not where the next one echoes.
func TestOutputBuffersAreTheFibers(t *testing.T) {
	s := serveRequestState(t, "", "CAIRO_MODE=fibers")
	if body, err := s.fetch("/unclosed"); err != nil || body != "ok" {
		t.Fatalf("got %q, %v", body, err)
	}
	if body, err := s.fetch("/nested"); err != nil || body != "from a fiber" {
		t.Fatalf("a fiber of the handler's own wrote %q (%v) into the handler's buffer, want %q", body, err, "from a fiber")
	}
	const n = 20
	bodies := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := time.Now()
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bodies[i], errs[i] = s.fetch(fmt.Sprintf("/buffered?name=%d", i))
		}()
	}
	wg.Wait()
	for i, body := range bodies {
		if want := fmt.Sprintf("page of %d, level 1", i); errs[i] != nil || body != want {
			t.Fatalf("request %d got %q (%v), want %q", i, body, errs[i], want)
		}
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("%d requests that wait 200 ms took %s on one thread: they did not run side by side", n, took)
	}
}

// The routes that echo what the request sent answer it as text, so a
// query with HTML in it is never a page of the server's.
func TestRequestStateEchoesAsText(t *testing.T) {
	s := serveRequestState(t, "session.auto_start = 1\n")
	html := url.QueryEscape("<script>alert(1)</script>")
	for _, path := range []string{"/login?as=" + html, "/me", "/peek?as=" + html, "/peek", "/deferred?who=" + html} {
		resp, err := http.Get("http://" + s.addr + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if ct := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || !strings.HasPrefix(ct, "text/plain") {
			t.Fatalf("%s: %d with Content-Type %q, want 200 as text/plain", path, resp.StatusCode, ct)
		}
	}
}

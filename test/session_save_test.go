package test

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sessionPage is testdata/sessions served in one of the ways that a page
// can have PHP's session, to one visitor, who keeps their cookie.
type sessionPage struct {
	nonblockingServer
	t      *testing.T
	client *http.Client
	store  string // the directory of the sessions
}

// eachSessionPage runs f on the page in each of those ways, on four PHP
// threads and with a second for each request.
func eachSessionPage(t *testing.T, ini string, f func(p sessionPage)) {
	for _, kind := range []string{"isolated", "classic", "scripts", "folder"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			dir, addr := t.TempDir(), freeAddr()
			file := filepath.Join(dir, "php.ini")
			if err := os.WriteFile(file, []byte(ini), 0o644); err != nil {
				t.Fatal(err)
			}
			args := []string{"testdata/sessions/server.php"}
			if kind == "folder" {
				args = []string{"--listen", addr, "--timeout", "1s", "testdata/sessions/site"}
			}
			store := filepath.Join(dir, "sessions")
			if err := os.Mkdir(store, 0o700); err != nil {
				t.Fatal(err)
			}
			jar, err := cookiejar.New(nil)
			if err != nil {
				t.Fatal(err)
			}
			s := serveArgsIn(t, "", addr, append([]string{"--threads", "4"}, args...), "KIND="+kind, "SESSIONS="+store, "CAIRO_PHP_INI="+file)
			f(sessionPage{s, t, &http.Client{Jar: jar, Timeout: 10 * time.Second}, store})
		})
	}
}

// get asks for the page with query and wants status and, for a 200, body.
func (p sessionPage) get(query string, status int, body string) {
	p.t.Helper()
	resp, err := p.client.Get("http://" + p.addr + "/visits.php" + query)
	if err != nil {
		p.t.Fatalf("GET %s: %v\n%s", query, err, p.logs.String())
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != status || status == 200 && string(got) != body {
		p.t.Fatalf("GET %s: %d %q, want %d %q\n%s", query, resp.StatusCode, got, status, body, p.logs.String())
	}
}

// stored waits until the one session of the store has data in it.
func (p sessionPage) stored(data string) {
	p.t.Helper()
	waitUntil(p.t, "the store has "+data, func() bool {
		files, _ := filepath.Glob(filepath.Join(p.store, "*"))
		if len(files) != 1 {
			return false
		}
		got, _ := os.ReadFile(files[0])
		return strings.Contains(string(got), data)
	})
}

// A visitor who has the answer may ask again at once, and another PHP
// thread may take that request: the session is stored by then, as it is
// under PHP-FPM, whose answer ends once PHP's request has. It is also where
// php.ini takes the function away that writes a session.
func TestASessionIsSavedBeforeItsAnswer(t *testing.T) {
	eachSessionPage(t, "disable_functions = session_write_close,session_commit,session_status\n", func(p sessionPage) {
		for _, want := range []string{"visit 1", "visit 2", "visit 3", "visit 4", "visit 5"} {
			p.get("", 200, want)
		}
	})
}

// A session is stored whatever became of its request, in a store that waits
// too: one that is past its deadline, one whose deadline passes while the
// session is stored, and one whose client left.
func TestASessionIsSavedForARequestThatEndedEarly(t *testing.T) {
	eachSessionPage(t, "", func(p sessionPage) {
		p.get("", 200, "visit 1")
		p.get("?work=3000", 504, "")
		p.stored("visits|i:2;")
		p.get("?work=950", 504, "")
		p.stored("visits|i:3;")

		ctx, leave := context.WithTimeout(p.t.Context(), 200*time.Millisecond)
		defer leave()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+p.addr+"/visits.php?work=500", nil)
		if err != nil {
			p.t.Fatal(err)
		}
		if resp, err := p.client.Do(req); err == nil {
			resp.Body.Close()
			p.t.Fatalf("the client had its answer (%d) before it left", resp.StatusCode)
		}
		p.stored("visits|i:4;")
		p.get("", 200, "visit 5")
	})
}

// A store that fails costs the visitor their session and not the page,
// which is whole by then, nor the next request of the thread.
func TestAPageIsAnsweredWhenItsSessionIsNotSaved(t *testing.T) {
	eachSessionPage(t, "", func(p sessionPage) {
		p.get("", 200, "visit 1")
		for range 3 {
			p.get("?store=throws", 200, "visit 2")
			p.get("?store=exits", 200, "visit 2")
		}
		p.get("", 200, "visit 2")
		waitUntil(p.t, "the log has the store's error", func() bool {
			return strings.Contains(p.logs.String(), "the store is down")
		})
	})
}

// A store that runs out of memory is a fatal error of its request and of no
// other. A script's page is whole and goes out, as under PHP-FPM; a
// handler's PHP request is its thread's, which ends with it.
func TestASessionStoreThatRunsOutOfMemory(t *testing.T) {
	needsMemoryLimit(t)
	eachSessionPage(t, "", func(p sessionPage) {
		status := 500
		if strings.HasSuffix(p.t.Name(), "/scripts") || strings.HasSuffix(p.t.Name(), "/folder") {
			status = 200
		}
		p.get("", 200, "visit 1")
		for range 5 {
			p.get("?store=exhausts", status, "visit 2")
			p.get("?store=throws", 200, "visit 2")
		}
		p.get("", 200, "visit 2")
	})
}

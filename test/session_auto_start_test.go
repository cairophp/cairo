package test

import (
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"testing"
	"time"
)

// With session.auto_start a visitor has their session before any code of the
// page runs, in every mode that has PHP's sessions: the first answer sets
// its cookie, and the next request has what the one before stored, on
// whichever thread. Only visitors have one: the PHP requests that Cairo
// starts for server.php and for its threads leave none in the store.
func TestPHPStartsTheSessionOfEachVisitor(t *testing.T) {
	eachSessionPage(t, "session.auto_start = 1\nsession.save_path = ${SESSIONS}\n", func(p sessionPage) {
		p.sessions(0)
		for _, want := range []string{"visit 1", "visit 2", "visit 3", "visit 4", "visit 5"} {
			p.get("", 200, want)
		}
		p.sessions(1)

		jar, err := cookiejar.New(nil)
		if err != nil {
			p.t.Fatal(err)
		}
		other := p
		other.client = &http.Client{Jar: jar, Timeout: 10 * time.Second}
		other.get("", 200, "visit 1")
		p.get("", 200, "visit 6")
		other.get("", 200, "visit 2")
		p.sessions(2)
	})
}

// sessions wants n sessions in the store.
func (p sessionPage) sessions(n int) {
	p.t.Helper()
	files, err := filepath.Glob(filepath.Join(p.store, "*"))
	if err != nil || len(files) != n {
		p.t.Fatalf("the store has %d sessions (%v), want %d\n%s", len(files), err, n, p.logs.String())
	}
}

// PHP names itself in a header of every answer where php.ini does not turn
// that off, which Cairo's answers do not have, and what else the page and
// PHP's session set is there.
func TestAPageWithASessionDoesNotNamePHP(t *testing.T) {
	eachSessionPage(t, "session.auto_start = 1\nexpose_php = 1\nsession.save_path = ${SESSIONS}\n", func(p sessionPage) {
		resp, err := p.client.Get("http://" + p.addr + "/visits.php")
		if err != nil {
			p.t.Fatal(err)
		}
		resp.Body.Close()
		if h := resp.Header; h.Get("X-Powered-By") != "" || len(h.Values("Set-Cookie")) != 1 || h.Get("Cache-Control") == "" {
			p.t.Fatalf("the answer has the headers %v, want the session's cookie and Cache-Control and no X-Powered-By", h)
		}
	})
}

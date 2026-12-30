package test

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// eachHandlerState serves testdata/handler-state in each mode on one thread,
// so a request comes after another on the same one. In fiber mode that is the
// program's own thread, and with two there is one that is not.
func eachHandlerState(t *testing.T, check func(t *testing.T, p *program)) {
	for _, m := range []struct{ name, threads string }{
		{"fibers", "1"}, {"fibers", "2"}, {"isolated", "1"}, {"classic", "1"},
	} {
		t.Run(m.name+m.threads, func(t *testing.T) {
			args := []string{"--threads", m.threads, "testdata/handler-state/server.php", "--token=secret"}
			p := serveProgram(t, "", args, "CAIRO_CONCURRENCY="+m.name)
			check(t, p)
			if status := p.stop(); status != 0 {
				t.Errorf("exit status %d\n%s", status, p.logs.String())
			}
		})
	}
}

func (p *program) page(path string) (http.Header, string) {
	p.t.Helper()
	client := http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get("http://" + p.addr + path)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	return resp.Header, strings.TrimSpace(string(body))
}

// header_register_callback() is called as the answer's head goes out, and is
// its own request's.
func TestHeaderCallbackOfAHandler(t *testing.T) {
	eachHandlerState(t, func(t *testing.T, p *program) {
		for i := range 4 {
			want := strconv.Itoa(i)
			if i == 3 {
				want = "" // sets none: the last request's is not there
			}
			h, body := p.page(fmt.Sprintf("/callback?n=%d", i))
			if body != "called" || h.Get("X-Late") != want || h.Get("X-Early") != "yes" {
				t.Errorf("request %d: %q, X-Late %q, X-Early %q, want X-Late %q", i, body, h.Get("X-Late"), h.Get("X-Early"), want)
			}
		}
	})
}

// A program's arguments are the program's: a page that prints $_SERVER shows
// none of them, and what the app put there is still in it.
func TestRequestsHaveNoCommandLine(t *testing.T) {
	const want = `{"argv":null,"argc":null,"self":null,"file":null,"setting":"kept","method":"GET","time":true}`
	eachHandlerState(t, func(t *testing.T, p *program) {
		for range 2 {
			if _, body := p.page("/server"); body != want {
				t.Errorf("got %s\nwant %s", body, want)
			}
		}
	})
}

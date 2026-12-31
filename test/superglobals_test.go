package test

// A request of fiber mode has its superglobals built where its code first
// uses one (internal/sapi/superglobals.h): each way that code can come to one
// first has to find them, as in the modes that build them before the handler.

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const superglobalsApp = "testdata/superglobals/server.php"

func serveSuperglobals(t *testing.T, mode, threads string, env ...string) *program {
	return serveProgram(t, "", []string{"--threads", threads, superglobalsApp}, append(env, "CAIRO_CONCURRENCY="+mode)...)
}

// superglobalWays are the names of the ways in the app.
func superglobalWays(t *testing.T) []string {
	t.Helper()
	source, err := os.ReadFile(superglobalsApp)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range regexp.MustCompile(`(?m)^    '([a-z-]+)' => `).FindAllSubmatch(source, -1) {
		names = append(names, string(m[1]))
	}
	if len(names) < 60 {
		t.Fatalf("found %d ways", len(names))
	}
	return names
}

// form is a request with a field and an upload.
func (p *program) form(path string) *http.Request {
	p.t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	w.WriteField("x", "y")
	if f, err := w.CreateFormFile("f", "a.txt"); err == nil {
		io.WriteString(f, "text")
	}
	w.Close()
	req, err := http.NewRequest("POST", "http://"+p.addr+path, &body)
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req
}

// answers asks for each way, by GET and as a form, all at once: requests
// that have their superglobals run beside others that have not.
func (p *program) answers(names []string) map[string]string {
	p.t.Helper()
	var mu sync.Mutex
	var wg sync.WaitGroup
	got := map[string]string{}
	slots := make(chan struct{}, 16)
	for i, name := range names {
		// The numbers are the request's own: what it finds is no other's.
		path := "/way/" + name + "?a=" + strconv.Itoa(i+1) + "&b=" + strconv.Itoa(1000+i)
		get, err := http.NewRequest("GET", "http://"+p.addr+path, nil)
		if err != nil {
			p.t.Fatal(err)
		}
		for _, req := range []*http.Request{get, p.form(path)} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				answer, err := p.ask(req)
				if err != nil || answer.status != 200 {
					p.t.Errorf("%s %s: %v, %+v", req.Method, path, err, answer)
				}
				mu.Lock()
				got[req.Method+" "+name] = answer.body
				mu.Unlock()
			}()
		}
	}
	wg.Wait()
	return got
}

func TestSuperglobalsAtEachFirstUse(t *testing.T) {
	names := superglobalWays(t)
	isolated := serveSuperglobals(t, "isolated", "2")
	want := isolated.answers(names)
	for name, value := range map[string]string{ // the isolated mode's own, where a mistake could be in both
		"GET read":            `{"value":"1"}`,
		"GET globals-by-name": `{"value":{"a":"` + strconv.Itoa(1+indexOf(names, "globals-by-name")) + `","b":"` + strconv.Itoa(1000+indexOf(names, "globals-by-name")) + `"}}`,
		"GET assert":          `{"value":"assert($_GET['a'] === 'x' || isset($GLOBALS['_GET']['z']))"}`,
		"POST post":           `{"value":{"x":"y"}}`,
		"POST files":          `{"value":{"f":["a.txt",4,true]}}`,
	} {
		if want[name] != value {
			t.Errorf("isolated: %s: %s, want %s", name, want[name], value)
		}
	}
	for _, mode := range []struct{ name, threads string }{{"fibers", "2"}, {"fibers", "1"}, {"classic", "2"}} {
		t.Run(mode.name+mode.threads, func(t *testing.T) {
			p := serveSuperglobals(t, mode.name, mode.threads)
			for range 3 {
				for name, value := range p.answers(names) {
					if value != want[name] {
						t.Errorf("%s: %s, want %s", name, value, want[name])
					}
				}
			}
			if status := p.stop(); status != 0 {
				t.Errorf("exit status %d", status)
			}
			if logs := p.logs.String(); strings.Contains(logs, "level=WARN") {
				t.Errorf("the log has warnings:\n%s", logs)
			}
		})
	}
}

func indexOf(names []string, name string) int {
	for i, n := range names {
		if n == name {
			return i
		}
	}
	return -1
}

func TestSuperglobalsAreNotBuiltUnused(t *testing.T) {
	p := serveSuperglobals(t, "fibers", "1")
	for range 3 {
		p.wants("/unused?a=7", plainAnswer{200, "Content-Type: application/json", `["7",false,false,"7",true]`})
	}
}

// PHP's session functions look for the visitor's session in the table of
// globals, and ask for nothing first.
func TestSuperglobalsForTheSession(t *testing.T) {
	p := serveSuperglobals(t, "fibers", "1", "CAIRO_SESSIONS="+t.TempDir())
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := http.Client{Jar: jar}
	for want := range 3 {
		resp, err := client.Get("http://" + p.addr + "/session")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != strconv.Itoa(want+1) {
			t.Fatalf("visit %d: %s", want+1, body)
		}
	}
}

// PHP reads the input before any code of the app runs, so its warning about
// that is for the log.
func TestSuperglobalsWarnTheLog(t *testing.T) {
	const warning = "Input variables exceeded 1000"
	query := "?a=1" + strings.Repeat("&v[]=1", 1100)
	p := serveSuperglobals(t, "fibers", "1")
	p.wants("/unused-at-all"+query, plainAnswer{200, "Content-Type: application/json", `{"ok":true}`})
	p.wants("/too-many"+query, plainAnswer{200, "Content-Type: application/json", `{"count":2}`})
	if status := p.stop(); status != 0 {
		t.Errorf("exit status %d", status)
	}
	if n := strings.Count(p.logs.String(), warning); n != 1 {
		t.Errorf("%d warnings, want the one of the request that used them:\n%s", n, p.logs.String())
	}
}

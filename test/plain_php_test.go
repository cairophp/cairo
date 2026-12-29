package test

// PHP's own way to read a request and to answer it, in every mode: what
// examples/plain-php does with $_GET, echo, header(), exit() and their kin.

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// plainAnswer is an answer as a test compares it: the headers without those
// of every answer.
type plainAnswer struct {
	status  int
	headers string
	body    string
}

func (p *program) ask(req *http.Request) (plainAnswer, error) {
	req.Header.Set("Cookie", "c=chip")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return plainAnswer{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	var headers []string
	for name, values := range resp.Header {
		if name != "Date" && name != "Content-Length" && name != "X-Content-Type-Options" {
			headers = append(headers, name+": "+strings.Join(values, ", "))
		}
	}
	slices.Sort(headers)
	return plainAnswer{resp.StatusCode, strings.Join(headers, "\n"), string(body)}, err
}

func (p *program) wants(path string, want plainAnswer) {
	p.t.Helper()
	req, err := http.NewRequest("GET", "http://"+p.addr+path, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	got, err := p.ask(req)
	got.body = strings.TrimSuffix(got.body, "\n") // of an answer that Go writes
	if err != nil || got != want {
		p.t.Errorf("GET %s: %v\n got %+v\nwant %+v", path, err, got, want)
	}
}

// eachPlainMode serves examples/plain-php in each mode. With one thread in
// fiber mode the requests run on the program's own.
func eachPlainMode(t *testing.T, check func(p *program, fibers bool)) {
	for _, mode := range []struct{ name, threads string }{
		{"fibers", "2"}, {"fibers", "1"}, {"isolated", "2"}, {"classic", "2"},
	} {
		t.Run(mode.name+mode.threads, func(t *testing.T) {
			p := serveProgram(t, "", []string{"--threads", mode.threads, "../examples/plain-php/server.php"},
				"CAIRO_CONCURRENCY="+mode.name)
			check(p, mode.name == "fibers")
			if status := p.stop(); status != 0 {
				t.Errorf("exit status %d", status)
			}
			if logs := p.logs.String(); strings.Contains(logs, "Warning") || strings.Contains(logs, "level=WARN") {
				t.Errorf("the log has warnings:\n%s", logs)
			}
			if out := p.out.String(); out != "" {
				t.Errorf("the program printed %q", out)
			}
		})
	}
}

func TestPlainPHPAnswers(t *testing.T) {
	const html = "Content-Type: text/html; charset=UTF-8"
	const failed = "Content-Type: text/plain; charset=utf-8"
	eachPlainMode(t, func(p *program, fibers bool) {
		// What a request finds before it did anything. The output of the
		// other modes is in a buffer from the start.
		buffers := "1"
		if fibers {
			buffers = "0"
		}
		clean := plainAnswer{200, "Content-Type: application/json", "[[],200,false," + buffers + ",[],[],[]]"}

		p.wants("/clean", clean)
		p.wants("/hello?name=%3CMona%3E", plainAnswer{200, html + "\nSet-Cookie: seen=1\nX-Page: hello", "<h1>Hello, &lt;Mona&gt;!</h1>"})
		p.wants("/old", plainAnswer{302, html + "\nLocation: /hello", ""})
		p.wants("/missing", plainAnswer{404, html, "No such page"})
		p.wants("/returned", plainAnswer{200, "Content-Type: application/json\nSet-Cookie: mine=1, seen=1\nX-Page: returned", `{"answer":42}`})
		p.wants("/data", plainAnswer{404, "Content-Type: application/problem+json", `{"error":"no such thing"}`})
		p.wants("/task", plainAnswer{200, failed, "exit() was called where a result has to be returned"})
		p.wants("/clean", clean)
		p.wants("/broken", plainAnswer{500, failed, "Internal Server Error"})
		p.wants("/clean", clean)
		p.wants("/endless", plainAnswer{504, failed, "gateway timeout"})
		p.wants("/clean", clean)
		p.wants("/clean", clean)
	})
}

// A request's $_SERVER has what the app put there as its thread started,
// under the request's own keys. In fiber mode, where apps read the thread's
// $_SERVER in a request before each had its own, the process's environment
// stays in it, but for names that are a request's headers.
func TestPlainPHPServerVariables(t *testing.T) {
	for _, mode := range []struct{ name, want string }{
		{"fibers", `["env","file",null,"GET",1]`}, {"isolated", `[null,"file",null,"GET",1]`}, {"classic", `[null,"file",null,"GET",1]`},
	} {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			p := serveProgram(t, "", []string{"--threads", "2", "testdata/server-vars/server.php"},
				"CAIRO_CONCURRENCY="+mode.name, "FROM_ENV=env", "HTTP_FROM_ENV=env", "REQUEST_METHOD=env")
			for range 3 {
				p.wants("/", plainAnswer{200, "Content-Type: application/json", mode.want})
			}
		})
	}
}

// What a handler echoes beside an answer that it returns is not in the answer.
// In fiber mode it goes to the server's output. Asked many times: the first
// version let go of whatever its C stack held there, and the process crashed.
func TestPlainPHPEchoBesideAnAnswer(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			p := serveProgram(t, "", []string{"--threads", "1", "testdata/echo-beside/server.php"}, "CAIRO_CONCURRENCY="+mode)
			const each = 20
			for i := range each {
				n := strconv.Itoa(i)
				p.wants("/value?n="+n, plainAnswer{200, "Content-Type: application/json", `{"n":"` + n + `"}`})
				p.wants("/response?n="+n, plainAnswer{200, "Content-Type: text/plain; charset=utf-8\nX-Seen: 1", "n=" + n})
			}
			if status := p.stop(); status != 0 {
				t.Errorf("exit status %d", status)
			}
			if lines := strings.Count(p.out.String(), "beside"); mode == "fibers" && lines != each*201 {
				t.Errorf("the server's output has %d of %d", lines, each*201)
			}
		})
	}
}

func TestPlainPHPReadsForms(t *testing.T) {
	eachPlainMode(t, func(p *program, _ bool) {
		post := func(contentType, body, want string) {
			t.Helper()
			req, err := http.NewRequest("POST", "http://"+p.addr+"/form?q=1&age=1", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", contentType)
			if got, err := p.ask(req); err != nil || got.status != 200 || got.body != want {
				p.t.Errorf("POST %q: %v\n got %+v\nwant %s", body, err, got, want)
			}
		}
		post("application/x-www-form-urlencoded", "age=7&x%5B%5D=y",
			`{"raw":"age=7&x%5B%5D=y","post":{"age":"7","x":["y"]},"request":{"q":"1","age":"7","x":["y"]},"age":7,"files":[]}`)
		post("application/json", `{"age":7}`,
			`{"raw":"{\"age\":7}","post":[],"request":{"q":"1","age":"1"},"age":null,"files":[]}`)
		var form bytes.Buffer
		w := multipart.NewWriter(&form)
		_ = w.WriteField("age", "8")
		if part, err := w.CreateFormFile("doc", "h.txt"); err != nil {
			t.Fatal(err)
		} else if _, err := part.Write([]byte("a file")); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		post(w.FormDataContentType(), form.String(),
			`{"raw":"","post":{"age":"8"},"request":{"q":"1","age":"8"},"age":8,"files":{"doc":"h.txt a file"}}`)
	})
}

// flush() sends what is there, and fastcgi_finish_request() ends the answer:
// the code of both waits half a second after it.
func TestPlainPHPSendsWhileItRuns(t *testing.T) {
	eachPlainMode(t, func(p *program, _ bool) {
		began := time.Now()
		resp, err := http.Get("http://" + p.addr + "/progress")
		if err != nil {
			p.t.Fatal(err)
		}
		defer resp.Body.Close()
		lines := bufio.NewReader(resp.Body)
		first, _ := lines.ReadString('\n')
		if since := time.Since(began); first != "started\n" || since > 450*time.Millisecond {
			p.t.Errorf("the first line was %q after %v", first, since)
		}
		rest, _ := io.ReadAll(lines)
		if since := time.Since(began); string(rest) != "done\n" || since < 450*time.Millisecond {
			p.t.Errorf("the rest was %q after %v", rest, since)
		}

		began = time.Now()
		if body := p.get("/early?name=Mona"); body != "thanks" || time.Since(began) > 450*time.Millisecond {
			p.t.Errorf("%q after %v", body, time.Since(began))
		}
		const line = "the work after the answer, for Mona"
		for time.Since(began) < 5*time.Second && !strings.Contains(p.logs.String(), line) {
			time.Sleep(20 * time.Millisecond)
		}
		if !strings.Contains(p.logs.String(), line) {
			p.t.Errorf("the work after the answer did not run:\n%s", p.logs.String())
		}
	})
}

// 50 requests that each wait a second run at once on ONE thread, and each
// has its own superglobals, headers, status and output after every wait.
func TestPlainPHPRequestsDoNotMixOnOneThread(t *testing.T) {
	p := serveProgram(t, "", []string{"--threads", "1", "../examples/plain-php/server.php"}, "CAIRO_CONCURRENCY=fibers")
	began := time.Now()
	var wg sync.WaitGroup
	for n := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name, status := fmt.Sprintf("name%d", n), 200+n%5
			if status == 204 {
				status = 404 // an answer with a body
			}
			path := fmt.Sprintf("/everything/%d?%s", n, url.Values{"name": {name}, "status": {fmt.Sprint(status)}}.Encode())
			head := fmt.Sprintf("%s %s chip %s %s %s %s", name, path, name, name, name, name)
			p.wants(path, plainAnswer{status, "Content-Type: text/html; charset=UTF-8\nX-Name: " + name + "\nX-Task: " + name,
				fmt.Sprintf("%s %d", head, len(head))})
		}()
	}
	wg.Wait()
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("50 requests of a second took %v on one thread", took)
	}
}

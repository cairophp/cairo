package test

import (
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const fiberScripts = "testdata/fiber-scripts/server.php"

// answer is one GET of the program's first server.
func (p *program) answer(path string) (status int, body string, err error) {
	client := http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get("http://" + p.addr + path)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(text), err
}

// atOnce asks for n pages at the same time, each with its own path and the
// answer it wants.
func (p *program) atOnce(n int, page func(i int) (path, want string)) {
	p.t.Helper()
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			path, want := page(i)
			if status, body, err := p.answer(path); err != nil || status != 200 || strings.TrimSpace(body) != want {
				p.t.Errorf("%s: %d %q %v, want %q", path, status, body, err, want)
			}
		}()
	}
	wg.Wait()
}

// ends stops the program and wants it to end well, with nothing in its log
// but what a server tells of itself.
func (p *program) ends(quiet bool) {
	p.t.Helper()
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(20 * time.Second):
		p.t.Fatal("the program did not stop")
	}
	if status := p.cmd.ProcessState.ExitCode(); status != 0 {
		p.t.Errorf("the program ended with status %d\n%s", status, p.logs.String())
	}
	for line := range strings.Lines(p.logs.String()) {
		if quiet && !strings.Contains(line, "level=INFO") {
			p.t.Errorf("logged: %s", line)
		}
	}
}

// Scripts that run at the same time on one PHP thread are each a PHP request
// of their own: their functions, classes and constants have the same names,
// and what PHP keeps for a whole PHP request (included files, statics,
// settings, stream wrappers, buffers, the last error) is each script's.
// Without opcache as well, where the texts of a script's code go with it.
func TestScriptsShareAThreadAndNothingElse(t *testing.T) {
	pages := []func(n int) (path, want string){
		func(n int) (string, string) {
			return fmt.Sprintf("/a.php?n=%d", n), fmt.Sprintf("a a2 a 2 %d %d 2 2 a  site", n, n)
		},
		func(n int) (string, string) {
			return fmt.Sprintf("/b.php?n=%d", n), fmt.Sprintf("b b2 b 2 %d %d 2 2  b site", n, n)
		},
		func(n int) (string, string) {
			return fmt.Sprintf("/loads.php?n=%d", n), fmt.Sprintf(`[["%d","l",2],[false,false],1,true]`, n)
		},
		func(n int) (string, string) {
			return fmt.Sprintf("/kept.php?n=%d", n), fmt.Sprintf("[%d] right and %d at the end", n, n)
		},
		func(n int) (string, string) {
			return fmt.Sprintf("/settings.php?n=%d", n), fmt.Sprintf(`[["14","",true,"UTC","128M"],true,"%dM",true]`, 100+n)
		},
		func(n int) (string, string) {
			return fmt.Sprintf("/named.php?n=%d", n), fmt.Sprintf(`[{"of":"named-value","n":"%d"},true,"%d","named-of",true,"named-job","named-later"]`, n, n)
		},
		func(int) (string, string) { return "/grows.php", "140" },
		func(n int) (string, string) {
			return fmt.Sprintf("/extensions.php?n=%d", n), fmt.Sprintf(`[[["UTF-8",["ASCII","UTF-8"],63,"UTF-8","neutral","UTF-8","pr",0,false,0,true,""],null],true,true,true,true,true]`+
				`<form><input type="hidden" name="added%d" value="%d" /></form>`, n, n)
		},
	}
	for name, flags := range map[string][]string{"opcache": nil, "no opcache": {"-d", "opcache.enable=0"}} {
		t.Run(name, func(t *testing.T) {
			p := serveProgram(t, "", append(flags, "--threads", "1", fiberScripts))
			for range 6 {
				p.atOnce(3*len(pages), func(i int) (string, string) { return pages[i%len(pages)](i) })
			}
			p.ends(true)
		})
	}
}

// ob_start('ob_gzhandler') compresses for the clients that accept it, and only
// for them, among scripts that run at the same time on one PHP thread.
func TestScriptsZipForTheirOwnClient(t *testing.T) {
	p := serveProgram(t, "", []string{"--threads", "1", fiberScripts})
	client := http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DisableCompression: true, DisableKeepAlives: true}}
	var wg sync.WaitGroup
	for i := range 60 {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("http://%s/zipped.php?n=%d", p.addr, i), nil)
			if err != nil {
				t.Error(err)
				return
			}
			accept := []string{"", "gzip", "deflate"}[i%3]
			if accept != "" {
				req.Header.Set("Accept-Encoding", accept)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			defer resp.Body.Close()
			var body io.Reader = resp.Body
			switch accept {
			case "gzip":
				body, err = gzip.NewReader(resp.Body)
			case "deflate":
				body, err = zlib.NewReader(resp.Body)
			}
			var text []byte
			if err == nil {
				text, err = io.ReadAll(body)
			}
			want := fmt.Sprintf("zipped %d %s", i, strings.Repeat(".", 100+i))
			if got := resp.Header.Get("Content-Encoding"); err != nil || got != accept || string(text) != want {
				t.Errorf("accepting %q: Content-Encoding %q, %q %v, want %q", accept, got, text, err, want)
			}
		})
	}
	wg.Wait()
	p.ends(true)
}

// A script that waits leaves its thread to the others.
func TestScriptsWaitSideBySideOnOneThread(t *testing.T) {
	p := serveProgram(t, "", []string{"--threads", "1", fiberScripts})
	start := time.Now()
	p.atOnce(50, func(i int) (string, string) {
		return fmt.Sprintf("/sleeps.php?n=%d", i), fmt.Sprintf("slept %d", i)
	})
	took := time.Since(start)
	t.Logf("50 scripts that each sleep 1 s, on 1 PHP thread: %v", took.Round(time.Millisecond))
	if took > 3*time.Second {
		t.Errorf("50 scripts that each sleep 1 s took %v on one PHP thread", took)
	}
	p.ends(true)
}

// Whatever ends a script ends that script alone: the request beside it goes
// on, with its objects' destructors, and so does the program, on its own
// thread too. PHP ends a whole PHP request after a fatal error, so a request
// thread is replaced after one, with what the script left; not after an error
// that the script asked for, whose stack is unwound.
func TestAScriptEndsAlone(t *testing.T) {
	ends := []struct {
		how    string
		status int
		body   string
		thread string // why the thread is replaced
	}{
		{"none", 200, "begun4000 destructor shutdown", ""},
		{"exit", 200, "begun exit destructor shutdown", ""},
		{"throw", 500, "begun destructor shutdown", ""},
		{"undefined", 500, "begun destructor shutdown", ""},
		{"user", 500, "begun shutdown", ""},
		{"compile", 500, "begun shutdown", "fatal_error"},
		{"memory", 500, "Internal Server Error\n", ""},
		{"hard", 500, "begun shutdown", "fatal_error"},
		{"spin", 504, "gateway timeout\n", ""},
	}
	hardLimit := hasHardLimit(t)
	for _, threads := range []string{"1", "2"} {
		for _, end := range ends {
			if noMemoryLimit() && (end.how == "memory" || end.how == "hard") || end.how == "hard" && !hardLimit {
				continue
			}
			t.Run(end.how+" on "+threads, func(t *testing.T) {
				p := serveProgram(t, "", []string{"--threads", threads, fiberScripts}, "CAIRO_TIMEOUT=1")
				beside := make(chan string)
				for range 4 {
					go func() {
						_, body, err := p.answer("/beside")
						beside <- fmt.Sprint(body, err)
					}()
				}
				time.Sleep(50 * time.Millisecond) // they are under way
				if status, body, err := p.answer("/ends.php?how=" + end.how); err != nil || status != end.status || body != end.body {
					t.Errorf("the script: %d %q %v, want %d %q", status, body, err, end.status, end.body)
				}
				for range 4 {
					if got := <-beside; !strings.HasPrefix(got, "beside ") || strings.HasSuffix(got, " 0<nil>") {
						t.Errorf("the request beside it: %q", got)
					}
				}
				p.atOnce(4, func(i int) (string, string) {
					return fmt.Sprintf("/a.php?n=%d", i), fmt.Sprintf("a a2 a 2 %d %d 2 2 a  site", i, i)
				})
				p.ends(false)
				replaced := strings.Contains(p.logs.String(), "recycling php thread")
				if want := end.thread != "" && threads != "1"; replaced != want || want && !strings.Contains(p.logs.String(), "reason="+end.thread) {
					t.Errorf("a thread was replaced: %v, want %v for %q\n%s", replaced, want, end.thread, p.logs.String())
				}
			})
		}
	}
}

// A program's own thread has nobody to take its place, so it goes on after
// every script that a fatal error ended, and what such a script had in its
// variables goes with it: they were read from frames that other calls had by
// then, which kept their memory (2 MB for each of these) and in the end took
// the server down.
func TestAThreadOutlivesTheScriptsThatDieOnIt(t *testing.T) {
	p := serveProgram(t, "", []string{"--threads", "1", fiberScripts})
	usage := func() int {
		_, body, err := p.answer("/usage")
		bytes, bad := strconv.Atoi(body)
		if err != nil || bad != nil {
			t.Fatalf("/usage: %q %v", body, err)
		}
		return bytes
	}
	before := usage()
	for i := range 60 {
		if status, body, err := p.answer("/ends.php?how=compile"); err != nil || status != 500 || body != "begun shutdown" {
			t.Fatalf("script %d: %d %q %v", i, status, body, err)
		}
	}
	if grown := usage() - before; grown > 20<<20 {
		t.Errorf("60 scripts that died left %d MB", grown>>20)
	}
	p.atOnce(4, func(i int) (string, string) {
		return fmt.Sprintf("/a.php?n=%d", i), fmt.Sprintf("a a2 a 2 %d %d 2 2 a  site", i, i)
	})
	p.ends(false)
}

// A script gives back all it had: its classes (enums, closures and anonymous
// ones too), functions, constants, and objects in cycles.
func TestScriptsLeaveNoMemory(t *testing.T) {
	for name, flags := range map[string][]string{"opcache": nil, "no opcache": {"-d", "opcache.enable=0"}} {
		t.Run(name, func(t *testing.T) {
			p := serveProgram(t, "", append(flags, "--threads", "1", fiberScripts))
			usage := func() int {
				for range 60 {
					p.atOnce(4, func(int) (string, string) { return "/grows.php", "140" })
				}
				bytes, err := strconv.Atoi(p.get("/usage"))
				if err != nil {
					t.Fatal(err)
				}
				return bytes
			}
			before := usage()
			if after := usage(); after-before > 100_000 {
				t.Errorf("240 scripts left %d bytes on their thread (%d, then %d)", after-before, before, after)
			}
			p.ends(true)
		})
	}
}

// A script sees the same request, server and settings in fiber mode as in
// classic mode.
func TestAScriptSeesTheSameInFiberMode(t *testing.T) {
	seen := map[string]map[string]any{}
	for _, mode := range []string{"fibers", "classic"} {
		p := serveProgram(t, "", []string{"--threads", "1", "-d", "opcache.enable=0", fiberScripts}, "CAIRO_CONCURRENCY="+mode)
		var first string
		for i := range 3 {
			body := p.get("/same.php/more?a[]=1&b=2")
			if i > 0 && body != first {
				t.Errorf("%s: answer %d is another than the first:\n%s\n%s", mode, i, body, first)
			}
			first = body
		}
		var values map[string]any
		if err := json.Unmarshal([]byte(first), &values); err != nil {
			t.Fatalf("%s: %v: %s", mode, err, first)
		}
		seen[mode] = values
		p.ends(true)
	}
	for key, want := range seen["classic"] {
		if got := seen["fibers"][key]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v in fiber mode, %v in classic mode", key, got, want)
		}
	}
}

// header_register_callback() is called as the answer's head goes out, for a
// handler's in every mode.
func TestHeaderCallbackOfAHandler(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"--threads", "1", "testdata/fiber-scripts/callback.php"}
			p := serveProgram(t, "", args, "CAIRO_CONCURRENCY="+mode)
			for i := range 4 {
				resp, err := http.Get(fmt.Sprintf("http://%s/?n=%d", p.addr, i))
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				late, early := resp.Header.Get("X-Late"), resp.Header.Get("X-Early")
				want := strconv.Itoa(i)
				if i == 3 {
					want = "" // sets no callback: the last request's is not there
				}
				if string(body) != "called" || late != want || early != "yes" {
					t.Errorf("request %d: %q, X-Late %q, X-Early %q, want X-Late %q", i, body, late, early, want)
				}
			}
			p.ends(true)
		})
	}
}

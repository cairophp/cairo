package test

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func startRequestPath(t *testing.T, mode string) string {
	t.Helper()
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "../examples/request-path/server.php", "--threads", "1", "--offload-threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_CONCURRENCY="+mode)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return "http://" + addr
}

// rawGet asks for target as it is written: Go's client would clean and
// encode a path of its own.
func rawGet(t *testing.T, base, target string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	path, query, _ := strings.Cut(target, "?")
	req.URL.Opaque, req.URL.RawQuery = path, query
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(body)
}

// A route's parameters stay where the route put them: a parameter of one
// part has no slash, none has a part that goes up, and a path with a
// control character is no request. A handler that joins a parameter to a
// directory then serves that directory's files only.
func TestPathParametersStayInTheirPlace(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated"} {
		t.Run(mode, func(t *testing.T) {
			base := startRequestPath(t, mode)
			for _, c := range []struct {
				target string
				status int
				body   string
			}{
				{"/files/readme.txt", 200, "a file of the app\n"},
				{"/files/readme%2Etxt", 200, "a file of the app\n"},
				{"/files/..%2Fserver.php", 404, ""},
				{"/files/%2E%2E%2Fserver.php", 404, ""},
				{"/files/%2e%2e", 404, ""},
				{"/files/readme.txt%00.png", 400, ""},
				{"/files/a%0D%0AX-Injected:%201", 400, ""},
				{"/tree/a/..%2F..%2Fserver.php", 404, ""},
				{"/tree/a%2Fb/c", 404, ""},
			} {
				status, _, body := rawGet(t, base, c.target)
				if status != c.status || c.body != "" && body != c.body {
					t.Errorf("GET %s: %d %q, want %d %q", c.target, status, body, c.status, c.body)
				}
				if strings.Contains(body, "<?php") {
					t.Errorf("GET %s: the answer is a source file", c.target)
				}
			}
		})
	}
}

// REQUEST_URI is the path as the client wrote it, in the superglobals and
// in the requests of the framework adapters, while the path and the
// parameters of a route are decoded once.
func TestRequestURIIsAsWritten(t *testing.T) {
	const target = "/tree/%22%3E%3Cb%3E/%2561dmin%3Fx/caf%C3%A9?q=%3Cb%3E"
	t.Run("isolated", func(t *testing.T) {
		status, _, body := rawGet(t, startRequestPath(t, "isolated"), target)
		var got map[string]string
		if err := json.Unmarshal([]byte(body), &got); err != nil || status != 200 {
			t.Fatalf("%d %s: %v", status, body, err)
		}
		want := map[string]string{
			"path":        "/tree/\"><b>/%61dmin?x/café",
			"top":         "\"><b>",
			"rest":        "%61dmin?x/café",
			"request_uri": target,
			"path_info":   "/tree/\"><b>/%61dmin?x/café",
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s = %q, want %q", k, got[k], v)
			}
		}
	})
	eachClassic(t, 1, func(t *testing.T, base string) {
		// The front controller prints REQUEST_URI.
		if _, _, body := rawGet(t, base, "/a%22%3E%3Cb%3E/x%3Fy?q=%3C1"); body != "front /a%22%3E%3Cb%3E/x%3Fy?q=%3C1 script=/index.php\n" {
			t.Errorf("the front controller got %q", body)
		}
		if status, _, _ := rawGet(t, base, "/a%0Ab"); status != 400 {
			t.Errorf("a path with a line break: %d, want 400", status)
		}
	})
	for _, mode := range []string{"fibers", "isolated"} {
		t.Run("adapters/"+mode, func(t *testing.T) {
			base := startFrameworks(t, mode)
			_, _, body := rawGet(t, base, "/any/%2561dmin%22?x=1")
			var psr map[string]any
			if err := json.Unmarshal([]byte(body), &psr); err != nil {
				t.Fatalf("%s: %v", body, err)
			}
			if uri, _ := psr["uri"].(string); !strings.HasSuffix(uri, "/any/%2561dmin%22?x=1") {
				t.Errorf("the PSR-7 request's URI is %q", uri)
			}
			_, _, body = rawGet(t, base, "/sf/%2561dmin")
			var sf map[string]any
			if err := json.Unmarshal([]byte(body), &sf); err != nil {
				t.Fatalf("%s: %v", body, err)
			}
			if sf["path"] != "/sf/%2561dmin" {
				t.Errorf("Symfony's path is %q, want it as written", sf["path"])
			}
		})
	}
}

// A directory of scripts() that is asked for without its slash is
// redirected to itself, whatever the path spelled before it.
func TestScriptsRedirectStaysOnTheHost(t *testing.T) {
	eachClassic(t, 1, func(t *testing.T, base string) {
		for target, want := range map[string]string{
			"/blog":                        "/blog/",
			"/blog?p=1":                    "/blog/?p=1",
			"/%2Fevil.example%2F..%2Fblog": "/blog/",
			"/%5Cevil.example%2F..%2Fblog": "/blog/",
		} {
			status, header, _ := rawGet(t, base, target)
			if got := header.Get("Location"); status != http.StatusMovedPermanently || got != want {
				t.Errorf("GET %s: %d to %q, want a redirect to %q", target, status, got, want)
			}
		}
	})
}

package test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

func startRequestHeaders(t *testing.T, mode string, env ...string) string {
	t.Helper()
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "../examples/request-headers/server.php", "--threads", "1", "--offload-threads", "1")
	cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_CONCURRENCY="+mode), env...)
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

// seen asks url with the headers given as they are spelled and returns the
// answer's status and its JSON.
func headersSeen(t *testing.T, url string, headers ...string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header[headers[i]] = append(req.Header[headers[i]], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
	}
	return resp.StatusCode, out
}

// The headers a client sends beside the ones a proxy set: with "_" or "."
// for "-" they would be the same variable to PHP and replace it. They and
// a Proxy header never reach PHP, in any mode.
var aliasHeaders = []string{
	"X-Forwarded-For", "10.0.0.1",
	"X_Forwarded_For", "6.6.6.6",
	"X.Forwarded.For", "6.6.6.6",
	"X_Sendfile_Type", "X-Accel-Redirect",
	"Proxy", "http://proxy.example:8080",
	"X-Plain-1", "kept",
}

func checkServerHeaders(t *testing.T, out map[string]any) {
	t.Helper()
	server, _ := out["server"].(map[string]any)
	if server["HTTP_X_FORWARDED_FOR"] != "10.0.0.1" || server["HTTP_X_PLAIN_1"] != "kept" {
		t.Errorf("$_SERVER has %v", server)
	}
	for _, key := range []string{"HTTP_PROXY", "HTTP_X_SENDFILE_TYPE"} {
		if v, ok := server[key]; ok {
			t.Errorf("$_SERVER[%s] is %v, from a header that is not PHP's to see", key, v)
		}
	}
	if out["env_proxy"] != false {
		t.Errorf("getenv('HTTP_PROXY') is %v", out["env_proxy"])
	}
}

func TestHeaderAliasesNeverReachPHP(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated"} {
		t.Run(mode, func(t *testing.T) {
			_, out := headersSeen(t, startRequestHeaders(t, mode)+"/seen", aliasHeaders...)
			if out["forwarded"] != "10.0.0.1" || out["underscore"] != nil || out["proxy"] != nil {
				t.Errorf("the request has %v", out)
			}
			if mode == "isolated" {
				checkServerHeaders(t, out)
			}
		})
	}
	eachClassic(t, 1, func(t *testing.T, base string) {
		_, out := headersSeen(t, base+"/headers.php", aliasHeaders...)
		checkServerHeaders(t, out)
	})
}

// Cookies are read as PHP reads them: a name is not decoded, so no other
// spelling stands for a __Host- cookie, the first of two with one name
// stays, and a header of more than max_input_vars cookies is cut there.
func TestCookiesByPHPsRules(t *testing.T) {
	const header = "sid=first; __%48ost-sid=planted; a.b=1; ..Host-x=planted; __Host-sid=real; sid=second; v=a%20b+c; arr[k]=1; arr[l]=2; empty; =none"
	want := map[string]any{
		"sid":          "first",
		"__%48ost-sid": "planted", // not the app's cookie: the name stays as it was sent
		"a_b":          "1",
		"__Host-sid":   "real",
		"v":            "a b+c",
		"arr":          map[string]any{"k": "1", "l": "2"},
		"empty":        "",
	}
	t.Run("isolated", func(t *testing.T) {
		_, out := headersSeen(t, startRequestHeaders(t, "isolated")+"/seen", "Cookie", header)
		if !reflect.DeepEqual(out["cookies"], want) {
			t.Errorf("$_COOKIE = %v, want %v", out["cookies"], want)
		}
	})
	eachClassic(t, 1, func(t *testing.T, base string) {
		_, out := headersSeen(t, base+"/headers.php", "Cookie", header)
		if !reflect.DeepEqual(out["cookies"], want) {
			t.Errorf("$_COOKIE = %v, want %v", out["cookies"], want)
		}
	})
	t.Run("adapters", func(t *testing.T) {
		req, _ := http.NewRequest("GET", startFrameworks(t, "fibers")+"/any", nil)
		req.Header.Set("Cookie", header)
		out, _ := doJSON(t, req, 201)
		if !reflect.DeepEqual(out["cookies"], want) {
			t.Errorf("the PSR-7 request's cookies = %v, want %v", out["cookies"], want)
		}
	})
	t.Run("many", func(t *testing.T) {
		var b strings.Builder
		for i := range 5000 {
			fmt.Fprintf(&b, "c%d=1; ", i)
		}
		_, out := headersSeen(t, startRequestHeaders(t, "isolated")+"/seen", "Cookie", b.String())
		if cookies, _ := out["cookies"].(map[string]any); len(cookies) != 1000 {
			t.Errorf("%d cookies of 5000 reached PHP, want max_input_vars (1000)", len(cookies))
		}
	})
}

// A request whose input makes PHP warn fails alone where the app's error
// handler throws on a warning, as Laravel's does: the thread serves on.
func TestInputWarningEndsOneRequest(t *testing.T) {
	base := startRequestHeaders(t, "isolated", "STRICT_ERRORS=1")
	if _, out := headersSeen(t, base+"/seen"); out["served"] != float64(1) {
		t.Fatalf("the first request: %v", out)
	}
	var query strings.Builder
	for i := range 1500 {
		fmt.Fprintf(&query, "v%d=1&", i)
	}
	if status, _ := headersSeen(t, base+"/seen?"+query.String()); status != http.StatusInternalServerError {
		t.Errorf("a query of 1500 variables under a handler that throws: %d, want 500", status)
	}
	if _, out := headersSeen(t, base+"/seen?a=1"); out["served"] != float64(2) || out["query"] != float64(1) {
		t.Errorf("the next request: %v, want the same thread's second", out)
	}
}

package test

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptrace"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fastcgi_finish_request() answers the client at once, and the script runs
// on after it, on its thread.
func TestClassicFinishRequest(t *testing.T) {
	eachClassic(t, 1, func(t *testing.T, base string) {
		start := time.Now()
		resp, body := classicGet(t, http.DefaultClient, base+"/finish.php")
		if body != "answered\n" || resp.ContentLength != 9 || time.Since(start) > 500*time.Millisecond {
			t.Errorf("finish.php: %q, length %d, after %v", body, resp.ContentLength, time.Since(start))
		}
		// The one thread runs the script to its end before the next request,
		// but for fiber mode, where the script waits aside.
		if _, body := classicGet(t, http.DefaultClient, base+"/state.php"); (time.Since(start) < 700*time.Millisecond) != inFiberMode(t) || !strings.Contains(body, `"hits":1`) {
			t.Errorf("next request after %v: %q", time.Since(start), body)
		}
	})
}

// headers_send(103) sends Early Hints before the page, and the credentials
// of Basic authentication are the script's, as under PHP-FPM.
func TestClassicEarlyHintsAndAuth(t *testing.T) {
	eachClassic(t, 1, func(t *testing.T, base string) {
		var hint string
		trace := &httptrace.ClientTrace{Got1xxResponse: func(code int, h textproto.MIMEHeader) error {
			if code == http.StatusEarlyHints {
				hint = h.Get("Link")
			}
			return nil
		}}
		req, _ := http.NewRequest(http.MethodGet, base+"/hints.php", nil)
		req.SetBasicAuth("ada", "secret")
		resp, err := http.DefaultClient.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if hint != "</style.css>; rel=preload; as=style" || resp.StatusCode != 200 || string(body) != "page user=ada\n" {
			t.Errorf("hints.php: hint %q, then %d %q", hint, resp.StatusCode, body)
		}
	})
}

// A page whose PHP fails after its last line (the callback of its buffer
// throws) is answered with a 500, as under PHP-FPM, and its thread takes
// the next request.
func TestClassicAnswersAPageThatFailsLate(t *testing.T) {
	eachClassic(t, 1, func(t *testing.T, base string) {
		client := &http.Client{Timeout: 5 * time.Second}
		for i := range 3 {
			resp, err := client.Get(base + "/late.php")
			if err != nil {
				t.Fatalf("request %d: %v", i, err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusInternalServerError {
				t.Errorf("request %d: status %d, want 500", i, resp.StatusCode)
			}
		}
		if _, body := classicGet(t, client, base+"/blog/"); body != "blog index\n" {
			t.Errorf("the request after: %q", body)
		}
	})
}

// PHP code that runs as the request shuts down (a session handler that
// writes then) has the request's own $_SERVER when it is the first to
// mention it. Without opcache, which builds $_SERVER with every file that
// it cached in a request that had it: Cairo's own, before each script.
func TestClassicServerVarsAtShutdown(t *testing.T) {
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("opcache.enable=0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, way := range classicWays {
		t.Run(way.name, func(t *testing.T) {
			base := way.start(t, 1, "CAIRO_PHP_INI="+ini)
			jar, _ := cookiejar.New(nil)
			client := &http.Client{Jar: jar}
			want := ""
			for _, query := range []string{"first=1", "second=" + strings.Repeat("x", 64), "third"} {
				resp, body := classicGet(t, client, base+"/noted.php?"+query)
				if body != "before="+want+"\n" {
					t.Fatalf("?%.12s: %.60q, want before=%.40s", query, body, want)
				}
				if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
					t.Fatalf("?%.12s: Content-Type %q: the query is echoed, so it is no HTML", query, ct)
				}
				want = query + " from 127.0.0.1"
			}
		})
	}
}

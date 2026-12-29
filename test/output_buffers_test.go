package test

import (
	"io"
	"net/http"
	"testing"
)

// Classic PHP's answer is what the handler echoed, through every buffer it
// left open, as PHP ends them with a request: also one that ob_end_flush()
// refuses to end, over which the thread looped for ever, and one that a
// callback of the app's stands in the place of Cairo's own.
func TestOutputBuffersEndWithTheirRequest(t *testing.T) {
	for _, mode := range []string{"isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/output-buffers/server.php", "CAIRO_MODE="+mode)
			for _, c := range []struct{ path, want string }{
				{"/fixed", "below inside"},
				{"/fixed/callback", "INSIDE"},
				{"/fixed/finish", "inside"},
				{"/own", "PAGE"},
			} {
				if body, err := s.fetch(c.path); err != nil || body != c.want {
					t.Fatalf("%s answered %q (%v), want %q", c.path, body, err, c.want)
				}
				if body, err := s.fetch("/all"); err != nil || body != "all at level 1" {
					t.Fatalf("the request after %s answered %q (%v)", c.path, body, err)
				}
			}
		})
	}
}

// A callback that throws as its request ends fails that request, and what
// the buffers below it held goes with it: the next request that flushes all
// levels answered with the page before its own.
func TestOutputOfAFailedCallbackStaysInItsRequest(t *testing.T) {
	for _, mode := range []string{"isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/output-buffers/server.php", "CAIRO_MODE="+mode)
			resp, err := http.Get("http://" + s.addr + "/throws")
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 500 {
				t.Fatalf("a callback that threw answered %d %q", resp.StatusCode, body)
			}
			if body, err := s.fetch("/all"); err != nil || body != "all at level 1" {
				t.Fatalf("the next request answered %q (%v)", body, err)
			}
		})
	}
}

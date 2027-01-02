package test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// The goroutine of a request that is alone in the server takes what the PHP
// threads queue for Go itself for a moment, in the place of the goroutine
// that collects it (look.go in the core): its own answer, a short one or
// one that Go is lent, the answers of the requests that came meanwhile, and
// the end of a thread that was replaced and the start of the next. One
// request after another, where a machine with CPUs to spare looks for each,
// and then many at once, each get their own answer, while the threads are
// replaced every 60 requests.
func TestEachRequestGetsItsOwnAnswerWhoeverCollectsIt(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := serveArgsIn(t, "", freeAddr(), []string{"testdata/look/server.php"}, "CAIRO_MODE="+mode)
			t.Cleanup(http.DefaultClient.CloseIdleConnections)
			want := func(i int) (path, body string) {
				pad := []int{0, 8192, 100, 2048}[i%4]
				return fmt.Sprintf("/n?n=%d&pad=%d", i, pad), fmt.Sprintf("%d:%s", i, strings.Repeat(".", pad))
			}
			for i := 0; i < 400; i++ {
				path, body := want(i)
				got, err := s.fetch(path)
				if err != nil {
					t.Fatal(err)
				}
				if got != body {
					t.Fatalf("request %d alone: %d bytes that begin %.20q, want %d that begin %.20q", i, len(got), got, len(body), body)
				}
			}
			paths := make([]string, 400)
			for i := range paths {
				paths[i], _ = want(1000 + i)
			}
			for i, got := range s.each(t, paths) {
				if _, body := want(1000 + i); got != body {
					t.Errorf("request %d among 400: %d bytes that begin %.20q, want %d that begin %.20q", 1000+i, len(got), got, len(body), body)
				}
			}
		})
	}
}

// More threads than the core has outboxes, so several have one in common: each request still gets its own answer, and the end of each
// thread that is replaced comes after the answers it gave.
func TestThreadsThatShareAnOutboxAnswerTheirOwnRequests(t *testing.T) {
	s := serveArgsIn(t, "", freeAddr(), []string{"testdata/look/server.php"}, "CAIRO_MODE=isolated", "CAIRO_LOOK_THREADS=20")
	t.Cleanup(http.DefaultClient.CloseIdleConnections)
	for round := range 5 {
		paths := make([]string, 400)
		for i := range paths {
			paths[i] = fmt.Sprintf("/n?n=%d&pad=%d", round*1000+i, 20*(i%3))
		}
		for i, got := range s.each(t, paths) {
			if want := fmt.Sprintf("%d:%s", round*1000+i, strings.Repeat(".", 20*(i%3))); got != want {
				t.Errorf("request %d: got %.40q, want %.40q", round*1000+i, got, want)
			}
		}
	}
}

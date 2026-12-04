package test

import (
	"testing"
)

// An extension that takes turns calls PHP back, and the callback waits for
// a task that calls the extension: the task's call is made, past the gate
// that the callback's own query holds, instead of waiting for a turn that
// only the callback's return would give it.
func TestCallbackOfAnExtensionThatTakesTurns(t *testing.T) {
	for _, mode := range []string{"fibers", "classic"} {
		t.Run(mode, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/nonblocking-callback/server.php", "CAIRO_CONCURRENCY="+mode)
			for _, path := range []string{"/callback", "/callback?same=1"} {
				// More than once: the gate is left as it was found.
				for i := 0; i < 3; i++ {
					body, err := s.fetch(path)
					if err != nil {
						t.Fatal(err)
					}
					var got struct {
						Got  any
						Took float64
					}
					decode(t, body, &got)
					if got.Got != float64(42) || got.Took > 1 {
						t.Errorf("%s, request %d: %s", path, i, body)
					}
				}
			}
		})
	}
}

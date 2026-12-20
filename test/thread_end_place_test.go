package test

import (
	"testing"
)

// A thread of isolated or classic mode has a place among the request threads
// that is one request's until that request's PHP is over, which is after its
// answer. A thread that ends between the two (a fatal error or exit() in the
// work a request left for afterwards) gives the place back all the same:
// with every thread ended so once, the server still answers.
func TestThreadThatEndsAfterItsAnswerGivesItsPlaceBack(t *testing.T) {
	needsMemoryLimit(t)
	for _, mode := range []string{"isolated", "classic"} {
		for _, path := range []string{"/crash/after", "/exit/after"} {
			t.Run(mode+path, func(t *testing.T) {
				fetch := serveSupervise(t, []string{"--threads", "2", "--offload-threads", "1"}, "CAIRO_CONCURRENCY="+mode)
				for i := 0; i < 2; i++ { // one for each thread: a free place is taken oldest first
					if code, body := fetch(path); code != 200 || body == "" {
						t.Fatalf("%s: %d %q, want 200: the thread ends after the answer", path, code, body)
					}
				}
				for i := 0; i < 4; i++ {
					if code, body := fetch("/boot"); code != 200 || body == "" {
						t.Fatalf("/boot after both threads ended: %d %q, want 200", code, body)
					}
				}
			})
		}
	}
}

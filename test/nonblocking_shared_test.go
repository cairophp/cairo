package test

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// A library puts several objects on one connection: a statement of a
// database connection, a channel of a broker's. With a gate for each
// connection they are tied to it, whether the connection made the object or
// the object was constructed from it, so fibers that each have such an
// object of ONE connection take turns on it and each reads its own answer.
// Fibers with a connection each still wait at the same time.
func TestObjectsOfOneConnectionShareItsGate(t *testing.T) {
	s := serveOnOneThread(t, "testdata/waits-ext/server.php", append(waitsExtension(t), "CAIRO_NB_LEVEL=connection")...)
	const n, answer = 5, 100 * time.Millisecond
	peer := linesAfter(t, answer)
	want := make([]string, n)
	for i := range want {
		want[i] = fmt.Sprintf(`"re:q%d"`, i+1)
	}
	type parts struct {
		Took    float64
		Answers []any
	}
	ask := func(query string) parts {
		t.Helper()
		var got parts
		body := s.whileWaiting(t, fmt.Sprintf("/parts?addr=%s&n=%d&%s", peer, n, query))
		decode(t, body, &got)
		if !strings.Contains(body, strings.Join(want, ",")) {
			t.Errorf("%s: %s", query, body)
		}
		return got
	}

	for _, through := range []string{"part", "new", "mixed", "link"} {
		got := ask("shared=1&through=" + through)
		if got.Took < 0.9*n*answer.Seconds() {
			t.Errorf("through=%s: %d questions on one connection, %s each, took %.2fs: they overlapped", through, n, answer, got.Took)
		}
	}
	for _, through := range []string{"part", "new"} {
		if got := ask("through=" + through); got.Took > 3*answer.Seconds() {
			t.Errorf("through=%s: %d questions, a connection each, took %.2fs: they took turns", through, n, got.Took)
		}
	}
}

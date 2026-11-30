package test

import (
	"testing"
)

// A library that keeps a lock of its own while it waits (a mutex across its
// wait, or one session that its callers wait for on a condition) froze the
// thread at the concurrent level: the fiber that holds it is parked, and
// the next one waited for it with the thread. Five fibers that are each
// inside for 0.3 s now go one after another, with the thread free.
func TestLockOfALibrarySuspendsOnlyTheFiber(t *testing.T) {
	env := append(waitsExtension(t), "CAIRO_NB_LEVEL=concurrent")
	for _, c := range []struct{ name, query string }{
		{"mutex", ""},
		{"condition", "&pool=1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/waits-ext/server.php", env...)
			var got struct{ Took float64 }
			decode(t, s.whileWaiting(t, "/library?n=5&ms=300"+c.query), &got)
			if got.Took < 1.45 || got.Took > 2.0 {
				t.Errorf("5 fibers that each hold the lock for 0.3s took %.2fs", got.Took)
			}
		})
	}
}

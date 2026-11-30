package test

import (
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// An object of a listed extension that waits when it goes (a connection
// that says goodbye to its server and waits for the answer): the free
// handler runs from wherever the last reference went, so no function of the
// extension is running. Its wait is the extension's all the same: it
// suspends the fiber, fibers overlap in it at `concurrent`, and take turns
// in it otherwise.
func TestObjectThatWaitsWhenItGoesSuspendsOnlyTheFiber(t *testing.T) {
	env := waitsExtension(t)
	const answer = 300 * time.Millisecond
	var goodbyes atomic.Int32
	server := serveConns(t, func(c *net.TCPConn) {
		var line string
		if _, err := fmt.Fscanln(c, &line); err != nil || line != "bye" {
			return
		}
		time.Sleep(answer)
		goodbyes.Add(1)
		fmt.Fprintln(c, "bye")
	})
	cases := []struct {
		level, query string
		n            int32
		least, most  float64 // seconds for all of them
	}{
		{"concurrent", "", 5, 0.25, 0.8},
		{"concurrent", "&thrown=1", 5, 0.25, 0.8},
		{"concurrent", "&sub=1", 5, 0.25, 0.8},
		{"turns", "", 3, 0.85, 1.4},
	}
	for _, c := range cases {
		t.Run(c.level+c.query, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/waits-ext/server.php", append(env, "CAIRO_NB_LEVEL="+c.level)...)
			goodbyes.Store(0)
			var got struct {
				Took   float64
				Thrown int32
			}
			decode(t, s.whileWaiting(t, fmt.Sprintf("/farewell?addr=%s&n=%d%s", server, c.n, c.query)), &got)
			if got.Took < c.least || got.Took > c.most {
				t.Errorf("%d connections that each wait %s for their goodbye took %.2fs", c.n, answer, got.Took)
			}
			if said := goodbyes.Load(); said != c.n {
				t.Errorf("%d of %d connections said goodbye", said, c.n)
			}
			if c.query == "&thrown=1" && got.Thrown != c.n {
				t.Errorf("%d of %d functions threw what they threw", got.Thrown, c.n)
			}
		})
	}
}

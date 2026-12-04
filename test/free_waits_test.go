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
// suspends the fiber, fibers overlap in it at `concurrent` and, each with
// an object of its own, at `perConnection`, and take turns in it otherwise. The same goes for a connection and a statement of PDO,
// whose classes are every driver's: they are under the entry of their
// connection's driver (`pdo:<driver>`).
func TestObjectThatWaitsWhenItGoesSuspendsOnlyTheFiber(t *testing.T) {
	env := waitsExtension(t)
	const answer = 300 * time.Millisecond
	var goodbyes atomic.Int32
	server := serveConns(t, func(c *net.TCPConn) {
		var line string
		for {
			if _, err := fmt.Fscanln(c, &line); err != nil || line != "bye" {
				return
			}
			time.Sleep(answer)
			goodbyes.Add(1)
			fmt.Fprintln(c, "bye")
		}
	})
	cases := []struct {
		level, list, route, query string
		n, said                   int32   // fibers, and the goodbyes of all of them
		least, most               float64 // seconds for all of them
	}{
		{"concurrent", "waits", "/farewell", "", 5, 5, 0.25, 0.8},
		{"concurrent", "waits", "/farewell", "&thrown=1", 5, 5, 0.25, 0.8},
		{"concurrent", "waits", "/farewell", "&sub=1", 5, 5, 0.25, 0.8},
		{"turns", "waits", "/farewell", "", 3, 3, 0.85, 1.4},
		{"connection", "waits", "/farewell", "", 5, 5, 0.25, 0.8},
		{"connection", "waits", "/farewell", "&sub=1", 5, 5, 0.25, 0.8},
		{"concurrent", "pdo:waits", "/pdo", "", 5, 5, 0.25, 0.8},
		{"concurrent", "pdo:waits", "/pdo", "&connect=1", 5, 5, 0.25, 0.8},
		{"concurrent", "pdo:waits", "/pdo", "&statement=1", 5, 10, 0.55, 1.1},
		{"turns", "pdo:waits", "/pdo", "&statement=1", 2, 4, 1.15, 1.7},
		{"connection", "pdo:waits", "/pdo", "&statement=1", 5, 10, 0.55, 1.1},
	}
	for _, c := range cases {
		t.Run(c.level+c.route+c.query, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/waits-ext/server.php", append(env, "CAIRO_NB_LEVEL="+c.level, "CAIRO_NB_LIST="+c.list)...)
			goodbyes.Store(0)
			var got struct {
				Took   float64
				Thrown int32
			}
			decode(t, s.whileWaiting(t, fmt.Sprintf("%s?addr=%s&n=%d%s", c.route, server, c.n, c.query)), &got)
			if got.Took < c.least || got.Took > c.most {
				t.Errorf("%d connections that each wait %s for their goodbye took %.2fs", c.n, answer, got.Took)
			}
			if said := goodbyes.Load(); said != c.said {
				t.Errorf("%d of %d goodbyes were said", said, c.said)
			}
			if c.query == "&thrown=1" && got.Thrown != c.n {
				t.Errorf("%d of %d functions threw what they threw", got.Thrown, c.n)
			}
		})
	}
}

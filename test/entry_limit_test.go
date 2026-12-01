package test

import (
	"fmt"
	"net"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A concurrent entry with a limit lets that many fibers of a thread inside
// at once, and the next one waits on its fiber for a place: six fibers
// that are each inside for 0.3 s go two at a time, with the thread free.
func TestEntryWithALimitLetsThatManyFibersInside(t *testing.T) {
	env := append(waitsExtension(t), "CAIRO_NB_LEVEL=concurrent")
	for _, c := range []struct {
		max         string
		least, most float64 // seconds for the six
	}{
		{"0", 0.25, 0.7},
		{"2", 0.85, 1.3},
		{"3", 0.55, 1.0},
		{"1", 1.75, 2.3},
	} {
		t.Run("max "+c.max, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/waits-ext/server.php", append(env, "CAIRO_NB_MAX="+c.max)...)
			var got struct{ Took float64 }
			decode(t, s.whileWaiting(t, "/inside?n=6&ms=300"), &got)
			if got.Took < c.least || got.Took > c.most {
				t.Errorf("6 fibers that are each inside for 0.3s took %.2fs", got.Took)
			}
		})
	}
}

// The same with ext-sockets in the example: six requests that each read
// for 0.3 s, two inside at a time.
func TestEntryWithALimitInTheExample(t *testing.T) {
	s := startNonblocking(t, "concurrent", "CAIRO_NB_MAX=2")
	took, err := s.together(6, "/sockets/ask?secs=0.3&addr="+pongAfter(t), "pong")
	if err != nil {
		t.Fatal(err)
	}
	if took < 850*time.Millisecond || took > 1400*time.Millisecond {
		t.Errorf("6 reads of 0.3s, two at a time, took %s", took.Round(time.Millisecond))
	}
}

// An object that waits when it goes takes a place too: of six connections
// that say goodbye, no more than two wait for the server's answer at once.
func TestEntryWithALimitCountsObjectsThatWaitWhenTheyGo(t *testing.T) {
	env := append(waitsExtension(t), "CAIRO_NB_LEVEL=concurrent", "CAIRO_NB_MAX=2")
	var now, most atomic.Int32
	server := serveConns(t, func(c *net.TCPConn) {
		var line string
		if _, err := fmt.Fscanln(c, &line); err != nil || line != "bye" {
			return
		}
		n := now.Add(1)
		for seen := most.Load(); n > seen && !most.CompareAndSwap(seen, n); seen = most.Load() {
		}
		time.Sleep(300 * time.Millisecond)
		now.Add(-1)
		fmt.Fprintln(c, "bye")
	})
	// An object of PDO's is under the entry of its connection's driver, so
	// that entry's limit is the one that counts it.
	for _, c := range []struct{ list, route string }{{"waits", "/farewell"}, {"pdo:waits", "/pdo"}} {
		t.Run(c.list, func(t *testing.T) {
			s := serveOnOneThread(t, "testdata/waits-ext/server.php", append(env, "CAIRO_NB_LIST="+c.list)...)
			most.Store(0)
			var got struct{ Took float64 }
			decode(t, s.whileWaiting(t, c.route+"?n=6&addr="+server), &got)
			if got.Took < 0.85 || got.Took > 1.3 {
				t.Errorf("6 goodbyes of 0.3s, two at a time, took %.2fs", got.Took)
			}
			if most.Load() != 2 {
				t.Errorf("%d connections waited for their goodbye at once, want 2", most.Load())
			}
		})
	}
}

// Oracle's client ends the process at the 22nd statement under way on one
// thread, so `pdo:oci` has a limit that the app did not have to name.
func TestOracleDriverHasALimitOfItsOwn(t *testing.T) {
	out, err := exec.Command(cairoBin, "php", "-r", `
		$e = Cairo\Internal\NonBlocking::entries(['pdo:oci' => 0, 'pdo:odbc' => 0, 'oci8' => 1, 'pdo:oci:x' => 0]);
		echo $e['pdo:oci'] >> 8, ' ', $e['pdo:odbc'] >> 8, ' ', $e['oci8'] >> 8, "\n";
		echo Cairo\Internal\NonBlocking::entries(['pdo:oci' => 20])['pdo:oci'] >> 8, "\n";
	`).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "16 0 0\n20" {
		t.Errorf("limits of pdo:oci, pdo:odbc and oci8, then pdo:oci with 20 named: %q", got)
	}
}

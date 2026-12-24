package test

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"testing"
	"time"
)

// slowPeer accepts connections and answers each with line after wait.
func slowPeer(t *testing.T, wait time.Duration, line string) string {
	t.Helper()
	peer, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	go func() {
		for {
			conn, err := peer.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				time.Sleep(wait)
				_, _ = conn.Write([]byte(line))
			}()
		}
	}()
	return peer.Addr().String()
}

// A stream's own timeout that the thread's clock cannot count to never comes:
// PHP_INT_MAX seconds is how code says "never". In a classic request, which
// has its deadline, a read under such a timeout waits for its peer, and one
// under a timeout that the clock does count ends there, as before.
func TestClassicStreamTimeoutThatNeverComes(t *testing.T) {
	peer := "CAIRO_SLOW_PEER=" + slowPeer(t, 300*time.Millisecond, "late\n")
	starts := map[string]func() string{
		"declared": func() string { return startClassic(t, 1, "CAIRO_TIMEOUT=5", peer) },
		"plain": func() string {
			addr := freeAddr()
			return startScripts(t, addr, []string{"../examples/classic/site", "--listen", addr, "--threads", "1", "--offload-threads", "1", "--timeout", "5s"}, []string{peer})
		},
	}
	const late, timedOut = `{"line":"late\n","timed_out":false}`, `{"line":false,"timed_out":true}`
	for name, start := range starts {
		t.Run(name, func(t *testing.T) {
			base := start()
			for _, c := range []struct {
				seconds int64
				micros  int
				want    string
				after   time.Duration
			}{
				{math.MaxInt64, 0, late, 250 * time.Millisecond},
				{10_000_000_000, 0, late, 250 * time.Millisecond},
				{5, 0, late, 250 * time.Millisecond},
				{0, 100_000, timedOut, 90 * time.Millisecond},
			} {
				begin := time.Now()
				resp, body := classicGet(t, http.DefaultClient, fmt.Sprintf("%s/patient.php?timeout=%d&micros=%d", base, c.seconds, c.micros))
				if took := time.Since(begin); resp.StatusCode != 200 || body != c.want || took < c.after {
					t.Errorf("a stream timeout of %d s and %d µs: %d %q after %v, want %q after %v or more", c.seconds, c.micros, resp.StatusCode, body, took, c.want, c.after)
				}
			}
		})
	}
}

package test

import (
	"bufio"
	"bytes"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// piecesServer answers each line, a letter, with 64 KiB of that letter in
// pieces of 8 KiB, 20 ms apart, and tells of each question it was asked.
func piecesServer(t *testing.T, asked chan<- string) string {
	t.Helper()
	return serveConns(t, func(c *net.TCPConn) {
		lines := bufio.NewScanner(c)
		for lines.Scan() {
			tag := lines.Text()
			select {
			case asked <- tag:
			default:
			}
			piece := bytes.Repeat([]byte(tag), 8192)
			for range 8 {
				if _, err := c.Write(piece); err != nil {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
	})
}

// A request reads an answer in pieces on a persistent connection and
// computes after each piece, while eight other requests of its thread use
// the same connection: each request reads its own answer or is refused
// while the other's is under way, and none reads part of another's.
func TestTimeSliceKeepsAnAnswerInPiecesWhole(t *testing.T) {
	get := serveSlices(t, "--time-slice", "1ms")
	asked := make(chan string, 16)
	addr := piecesServer(t, asked)
	first := make(chan string, 1)
	go func() { first <- get("/pieces?addr=" + addr + "&tag=a&ms=8") }()
	select {
	case <-asked: // the first request reads its answer
	case <-time.After(5 * time.Second):
		t.Fatal("the first request never asked")
	}
	// The others ask again and again until the first has its answer, so
	// some come while it computes between two pieces.
	done := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				if got := get("/pieces?addr=" + addr + "&tag=b&ms=0"); got != "own" && got != "refused" {
					t.Errorf("a request that came while an answer was under way: %q", got)
				}
			}
		}()
	}
	got := <-first
	close(done)
	wg.Wait()
	if got != "own" {
		t.Errorf("the request that read its answer in pieces: %q", got)
	}
}

// PHP's last error, last JSON error and the errors of the last date it
// parsed are the thread's. Four requests each
// raise their own, compute, and read them, while they are switched every
// millisecond: each reads its own every time.
func TestTimeSliceLeavesTheLastErrorWithItsCode(t *testing.T) {
	get := serveSlices(t, "--time-slice", "1ms")
	var wg sync.WaitGroup
	for _, id := range strings.Split("abcd", "") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if wrong := get("/errors?id=" + id + "&ms=300"); wrong != "0" {
				t.Errorf("request %s read another's last error %s times, want 0", id, wrong)
			}
		}()
	}
	wg.Wait()
}

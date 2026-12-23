package test

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// said is what /persistent answers: the line it sent and the line it got.
type said struct {
	Said  string `json:"said"`
	Heard string `json:"heard"`
}

func (s nonblockingServer) say(t *testing.T, addr, query string) said {
	t.Helper()
	body, err := s.fetch("/persistent?addr=" + addr + "&" + query)
	if err != nil {
		t.Fatal(err)
	}
	var got said
	decode(t, body, &got)
	return got
}

// PHP has one persistent stream for all requests of a thread. A request
// that uses it while another waits for its answer on it is refused, where
// it took that answer for its own: the second request here holds the thread
// while the first one's answer arrives, and then asks. It holds the thread by
// computing, so the server has no time slices.
func TestPersistentStreamAnswersTheRequestThatAsked(t *testing.T) {
	s := startNonblocking(t, "off", "CAIRO_TIME_SLICE=0")
	addr := linesAfter(t, 100*time.Millisecond)

	first := make(chan said, 1)
	go func() { first <- s.say(t, addr, "say=first") }()
	second := s.say(t, addr, "say=second&after=0.05&hold=0.1")
	if !strings.Contains(second.Heard, "in use by another fiber") {
		t.Errorf("a request that used the stream in the middle of another's question heard %q", second.Heard)
	}
	if got := <-first; got.Heard != "re:first" {
		t.Errorf("the request that asked first heard %q", got.Heard)
	}
	// The stream is whole: the next request has it to itself.
	if got := s.say(t, addr, "say=third"); got.Heard != "re:third" {
		t.Errorf("the next request heard %q", got.Heard)
	}
}

// Requests that open the same persistent stream at the same moment: each
// connects on a stream of its own, and PHP's list never has a stream
// without its socket, which PHP frees under the fiber that connects it.
// Every request hears its own answer or is refused, and the server lives.
// (Under AddressSanitizer, main's binary ends here with a use after free.)
func TestPersistentStreamOpenedByManyAtOnce(t *testing.T) {
	s := startNonblocking(t, "off")
	addr := linesAfter(t, 20*time.Millisecond)
	for round := 0; round < 3; round++ {
		var wg sync.WaitGroup
		answered := make(chan bool, 16)
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				word := fmt.Sprintf("w%d", i)
				got := s.say(t, addr, "say="+word)
				if got.Heard != "re:"+word && !strings.Contains(got.Heard, "in use by another fiber") {
					t.Errorf("round %d: the request that said %q heard %q", round, word, got.Heard)
				}
				answered <- got.Heard == "re:"+word
			}()
		}
		wg.Wait()
		close(answered)
		any := false
		for ok := range answered {
			any = any || ok
		}
		if !any {
			t.Errorf("round %d: no request was answered", round)
		}
	}
	if _, err := s.fetch("/ping"); err != nil {
		t.Fatal(err)
	}
}

// A read that the request's deadline ends leaves its question open: the
// connection is cut, so the answer that still comes is nobody's. The next
// request on the persistent stream gets a new connection and its own answer.
func TestStreamCutAtADeadlineAnswersNobodyElse(t *testing.T) {
	s := startNonblocking(t, "off")
	addr := linesAfter(t, 300*time.Millisecond)

	if got := s.say(t, addr, "say=first&within=0.1"); got.Heard != "deadline" {
		t.Fatalf("a read of 0.3s under a deadline of 0.1s heard %q", got.Heard)
	}
	time.Sleep(400 * time.Millisecond) // the first answer has been sent by now
	if got := s.say(t, addr, "say=second"); got.Heard != "re:second" {
		t.Errorf("the request after a read that was cut heard %q", got.Heard)
	}
}

// The same for a socket of ext-sockets that a client keeps from one request
// to the next: the read that the deadline ended cut it, so the next request
// finds it closed, where it read the answer to the question before its own.
func TestSocketCutAtADeadlineAnswersNobodyElse(t *testing.T) {
	s := startNonblocking(t, "turns")
	addr := linesAfter(t, 300*time.Millisecond)
	ask := func(query string) said {
		t.Helper()
		body, err := s.fetch("/sockets/kept?addr=" + addr + "&" + query)
		if err != nil {
			t.Fatal(err)
		}
		var got said
		decode(t, body, &got)
		return got
	}

	if got := ask("say=first&within=0.1"); got.Heard != "deadline" {
		t.Fatalf("a read of 0.3s under a deadline of 0.1s heard %q", got.Heard)
	}
	time.Sleep(400 * time.Millisecond) // the first answer has been sent by now
	if got := ask("say=second"); got.Heard != "closed" {
		t.Errorf("the request after a read that was cut heard %q", got.Heard)
	}
	if got := ask("say=third"); got.Heard != "re:third" {
		t.Errorf("the request on a new connection heard %q", got.Heard)
	}
}

// A wait for a file lock that a deadline ends leaves nothing behind: no
// descriptor of the file, and no thread that waits for the lock in its
// place. The lock is held here for the whole test.
func TestLockLeftAtADeadlineHoldsNothing(t *testing.T) {
	s := startNonblocking(t, "off")
	file := filepath.Join(t.TempDir(), "lock")
	held, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	at := "file=" + url.QueryEscape(file)
	took, err := s.together(20, "/lock?within=0.2&"+at, `"locked":"deadline"`)
	if err != nil {
		t.Fatal(err)
	}
	if took > time.Second {
		t.Errorf("20 waits for a lock under a deadline of 0.2s, on one thread, took %s", took.Round(time.Millisecond))
	}
	if _, err := s.together(1, "/open?"+at, `"open":0`); err != nil {
		t.Errorf("after the waits were given up: %v", err)
	}
}

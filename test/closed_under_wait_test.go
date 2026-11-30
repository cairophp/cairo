package test

import (
	"net"
	"strings"
	"testing"
	"time"
)

// A descriptor that one fiber closes while another waits on it: the kernel
// drops it from the thread's epoll, so nothing would wake that fiber, and
// what the close frees is what its read still uses. The close ends the wait
// first, and the fiber that waited is out of its call before the close
// returns. A pipe of PHP's own, and a socket of a listed extension.
func TestDescriptorClosedUnderAWaitEndsTheWait(t *testing.T) {
	s := startNonblocking(t, "concurrent")
	// Takes the connection and says nothing for longer than the test waits.
	silent := serveConns(t, func(c *net.TCPConn) { time.Sleep(5 * time.Second) })
	for _, path := range []string{"/closed/pipe", "/closed/socket?addr=" + silent} {
		var got struct {
			Read any
			Took float64
		}
		body, err := s.fetch(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		decode(t, body, &got)
		if got.Read != false || got.Took > 0.3 {
			t.Errorf("%s: the read of the other fiber: %+v", path, got)
		}
	}
	if body, err := s.fetch("/ping"); err != nil || body != "pong" {
		t.Errorf("after the closes: %q, %v", body, err)
	}
}

// A fiber that waits inside a library for its connection is left alone when
// another fiber closes that connection: woken there, the library would give
// the connection up a second time, while the fiber that closes is in the
// middle of doing so. Its wait goes on to its own end, and the close does
// not wait for it.
func TestConnectionClosedUnderALibrarysWaitLeavesItAlone(t *testing.T) {
	s := serveOnOneThread(t, "testdata/waits-ext/server.php", waitsExtension(t)...)
	silent := serveConns(t, func(c *net.TCPConn) { time.Sleep(5 * time.Second) })
	var got struct {
		Poll         int
		Closed, Took float64
	}
	body, err := s.fetch("/closed?addr=" + silent)
	if err != nil {
		t.Fatal(err)
	}
	decode(t, body, &got)
	if got.Poll != 0 || got.Closed > 0.3 || got.Took < 0.4 || got.Took > 0.9 {
		t.Errorf("a poll of 0.5s on a connection closed after 0.1s: %+v", got)
	}
	if body, err := s.fetch("/ping"); err != nil || body != "pong" {
		t.Errorf("after the close: %q, %v", body, err)
	}
}

// Fibers that share a connection of an extension whose calls overlap
// (`concurrent: true`): the second wait on its socket is refused, and the
// log says which function it was and what to do.
func TestSharedConnectionOfAConcurrentExtensionIsReported(t *testing.T) {
	s := startNonblocking(t, "concurrent")
	// The answer does not matter here: the tasks fail or read each other's.
	_, _ = s.fetch("/sockets/shared?addr=" + linesAfter(t, 100*time.Millisecond))
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(s.logs.String(), "wait on one connection") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	logs := s.logs.String()
	if !strings.Contains(logs, "two fibers of a PHP thread wait on one connection") || !strings.Contains(logs, "function=socket_read") || !strings.Contains(logs, "extension=sockets") {
		t.Fatalf("no report that names socket_read of ext-sockets:\n%s", logs)
	}
}

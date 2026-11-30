package test

import (
	"net"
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

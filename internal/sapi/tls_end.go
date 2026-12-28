package sapi

import (
	"context"

	"golang.org/x/sys/unix"
)

// FinishTLS waits until ctx ends for the TLS streams that PHP has closed: a
// stream's last bytes, and the close_notify that says they are all, are sent
// by its pump, and a process that ended before it had sent them would cut
// them off. A stream that PHP still has open is not waited for: that PHP did
// not end, and nothing says when it would.
func FinishTLS(ctx context.Context) {
	tlsSessions.Range(func(_, v any) bool {
		s := v.(*tlsSession)
		if !s.closedByPHP() {
			return true
		}
		select {
		case <-s.ended:
			return true
		case <-ctx.Done():
			return false
		}
	})
}

// closedByPHP reports whether PHP's end of the socket pair is closed, also
// while what it wrote is still to be read.
func (s *tlsSession) closedByPHP() bool {
	raw, err := s.local.SyscallConn()
	if err != nil {
		return true
	}
	closed := true // the pump has closed its own end since
	_ = raw.Control(func(fd uintptr) {
		p := []unix.PollFd{{Fd: int32(fd)}}
		_, err := unix.Poll(p, 0)
		closed = err == nil && p[0].Revents&unix.POLLHUP != 0
	})
	return closed
}

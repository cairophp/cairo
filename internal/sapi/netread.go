package sapi

import (
	"fmt"
	"io"
	"slices"
)

// A read takes netMaxRead bytes at most. The length is often what the peer
// announced, and the bytes are Go's memory, which PHP's memory_limit does
// not count: a protocol with longer messages reads them in pieces. A read
// of an exact length starts with netReadAhead bytes of memory and gets more
// as the bytes arrive, and a read of what has arrived returns netReadSome
// bytes at most.
const (
	netMaxRead   = 16 << 20
	netReadAhead = 64 << 10
	netReadSome  = 1 << 20
)

var errReadTooLong = fmt.Errorf("a read takes %d bytes at most", netMaxRead)

// readExact reads n bytes from r, into memory that grows with what arrives.
func readExact(r io.Reader, n int) ([]byte, error) {
	out := make([]byte, 0, min(n, netReadAhead))
	for len(out) < n {
		if len(out) == cap(out) {
			out = slices.Grow(out, min(n-len(out), len(out)))
		}
		m, err := r.Read(out[len(out):min(cap(out), n)])
		out = out[:len(out)+m]
		if err == io.EOF && len(out) > 0 && len(out) < n {
			err = io.ErrUnexpectedEOF
		}
		if err != nil && len(out) < n {
			return out, err
		}
	}
	return out, nil
}

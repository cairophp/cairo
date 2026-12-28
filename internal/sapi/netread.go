package sapi

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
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

var (
	errReadTooLong  = fmt.Errorf("a read takes %d bytes at most", netMaxRead)
	errReadNegative = errors.New("a read cannot take less than no bytes")
)

// netRead reads up to max bytes ("some"), exactly max ("exact"), or up to and
// including eol, at most max bytes ("line"). No bytes at all are there at
// once: a message of a protocol can have an empty body. EOF before any byte
// is {"eof": true}; "exact" and "line" return what they got with "eof" set
// when the peer closed early.
func netRead(ctx context.Context, req netRequest) map[string]any {
	nc, ok := loadConn(req.ID)
	switch {
	case !ok:
		return netFail("closed", net.ErrClosed)
	case req.Max > netMaxRead:
		return netFail("io", errReadTooLong)
	case req.Max < 0:
		return netFail("io", errReadNegative)
	case req.Max == 0:
		return map[string]any{"ok": true, "data": ""}
	}
	var out []byte
	err := nc.wait(ctx, nc.reading, req.Timeout, nc.conn.SetReadDeadline, func() (err error) {
		out, err = nc.r.take(req.Mode, req.Max, req.EOL)
		return err
	})
	if err != nil && !ended(err) {
		return netErr(err)
	}
	return map[string]any{"ok": true, "data": out, "eof": err != nil}
}

// ended tells whether a read failed because the stream has ended.
func ended(err error) bool { return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) }

// netReader reads a connection. What a read had taken when it failed, as at
// its time limit, is held for the next one, which begins with it.
type netReader struct {
	held []byte
	buf  *bufio.Reader
}

func (r *netReader) Read(p []byte) (int, error) {
	if len(r.held) > 0 {
		n := copy(p, r.held)
		r.held = r.held[n:]
		return n, nil
	}
	return r.buf.Read(p)
}

func (r *netReader) ReadByte() (byte, error) {
	if len(r.held) > 0 {
		b := r.held[0]
		r.held = r.held[1:]
		return b, nil
	}
	return r.buf.ReadByte()
}

func (r *netReader) take(mode string, max int, eol string) (out []byte, err error) {
	switch mode {
	case "exact":
		out, err = readExact(r, max)
	case "line":
		out, err = readLine(r, max, cmp.Or(eol, "\n"))
	default:
		buf := make([]byte, min(max, netReadSome))
		n, err := r.Read(buf)
		if n > 0 {
			return buf[:n], nil
		}
		return nil, err
	}
	if err != nil && !ended(err) {
		r.held, out = out, nil // it had taken all that was held before it failed
	}
	return out, err
}

// readLine reads up to and including eol, n bytes at most.
func readLine(r io.ByteReader, n int, eol string) (out []byte, err error) {
	for len(out) < n && !bytes.HasSuffix(out, []byte(eol)) {
		b, err := r.ReadByte()
		if err != nil {
			return out, err
		}
		out = append(out, b)
	}
	return out, nil
}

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

package httpserver

import (
	"context"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// How a large body goes from PHP's own memory to its client. PHP's string is
// only read while nobody waits (wire.Lent), and a write of net/http's waits
// for the client. So the connection under net/http knows of the body that is
// lent (lentConn.lend): it holds back the head that comes before it, sends
// both with a write that does not wait, and has what the client did not take
// at once copied before it waits. For HTTP/1 without TLS: everything else
// writes a copy (response.keep).

// lentMin is the size from which a body goes this way: from there on it can
// be PHP's own string (LEND_MIN in internal/core/lend.c), and a smaller one is
// in net/http's buffers for the most part.
const lentMin = 16 << 10

// lentListener gives the server lentConns.
type lentListener struct{ net.Listener }

func (l lentListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if tcp, ok := c.(*net.TCPConn); ok {
		return &lentConn{TCPConn: tcp}, err
	}
	return c, err
}

type lentConnKey struct{}

func withLentConn(ctx context.Context, c net.Conn) context.Context {
	if lc, ok := c.(*lentConn); ok {
		return context.WithValue(ctx, lentConnKey{}, lc)
	}
	return ctx
}

// lentConnOf is the connection that the answer to req is written to and
// nothing else, or nil.
func lentConnOf(req *http.Request) *lentConn {
	if req.ProtoMajor != 1 {
		return nil // the requests of an HTTP/2 connection share it
	}
	c, _ := req.Context().Value(lentConnKey{}).(*lentConn)
	return c
}

// lentConn is a client's connection. What it has besides is the goroutine's
// that writes the answer.
type lentConn struct {
	*net.TCPConn
	r    *response // whose body is lent, from lend to settle
	pace time.Duration
	held []byte // written before the body: the head, and what a buffer took of the body
}

func (c *lentConn) lend(r *response, pace time.Duration) { c.r, c.pace = r, pace }

// settle ends what lend began. Where the body was not written (the answer to
// a HEAD, or one that something else is sent in place of) it is given back,
// before the client is waited for.
func (c *lentConn) settle() {
	if c.r != nil {
		c.r.free()
		c.r = nil
	}
	if err := c.writeHeld(); err != nil {
		_ = c.Close() // the next answer would begin in the middle of this one
	}
}

// writeHeld writes what was held back.
func (c *lentConn) writeHeld() error {
	if len(c.held) == 0 {
		return nil
	}
	held := c.held
	c.held = nil
	_, err := c.writeRest(held)
	return err
}

// ReadFrom is how net/http has a file sent (sendfile(2)): what was written
// before it goes first.
func (c *lentConn) ReadFrom(r io.Reader) (int64, error) {
	if err := c.writeHeld(); err != nil {
		return 0, err
	}
	return c.TCPConn.ReadFrom(r)
}

// Write holds back what comes before the end of the lent body. The write
// that ends the body is the last that reads it: whoever wrote it, the buffers
// of net/http or a middleware's writer, has nothing of it left to write.
func (c *lentConn) Write(p []byte) (int, error) {
	if c.r == nil {
		return c.TCPConn.Write(p)
	}
	if !endsWith(c.r.body, p) {
		c.held = append(c.held, p...)
		return len(p), nil
	}
	r, held := c.r, c.held
	c.r, c.held = nil, nil
	n, err := c.writeNow(held, p)
	if err != nil || n == len(held)+len(p) {
		return max(n-len(held), 0), err
	}
	// The client is slower than the answer: PHP has its string back.
	unsent := min(len(held)+len(p)-n, len(p))
	r.body = r.lent.Keep(len(r.body) - unsent)
	if n < len(held) {
		if _, err := c.writeRest(held[n:]); err != nil {
			return 0, err
		}
	}
	n, err = c.writeRest(r.body)
	return len(p) - unsent + n, err
}

// endsWith reports whether p is the end of body: the same memory, not the
// same bytes.
func endsWith(body, p []byte) bool {
	return len(p) > 0 && len(p) <= len(body) && unsafe.SliceData(p) == unsafe.SliceData(body[len(body)-len(p):])
}

// writeNow writes what the socket takes of head and body without waiting,
// and returns how much that was.
func (c *lentConn) writeNow(head, body []byte) (n int, err error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var failed error
	err = raw.Write(func(fd uintptr) bool {
		for left := [][]byte{head, body}; n < len(head)+len(body); {
			var w int
			if w, failed = unix.Writev(int(fd), left); failed == syscall.EINTR {
				continue
			}
			if failed != nil {
				break
			}
			n += w
			left = [][]byte{head[min(n, len(head)):], body[max(n-len(head), 0):]}
		}
		return true // what is left is not waited for here
	})
	if failed != nil && failed != syscall.EAGAIN {
		err = failed
	}
	return n, err
}

// writeRest writes b as writePaced does.
func (c *lentConn) writeRest(b []byte) (int, error) {
	if c.pace <= 0 {
		return c.TCPConn.Write(b)
	}
	n := 0
	for n < len(b) {
		_ = c.SetWriteDeadline(time.Now().Add(c.pace))
		w, err := c.TCPConn.Write(b[n:min(n+stallPiece, len(b))])
		n += w
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

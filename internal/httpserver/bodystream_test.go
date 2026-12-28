package httpserver

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// deadlines is a ResponseWriter that counts the read deadlines it is set,
// and fails the read under way at one, as a connection does.
type deadlines struct {
	*httptest.ResponseRecorder
	set  atomic.Int32
	body *io.PipeReader
}

func (d *deadlines) SetReadDeadline(at time.Time) error {
	d.set.Add(1)
	if !at.IsZero() && d.body != nil {
		_ = d.body.CloseWithError(context.DeadlineExceeded)
	}
	return nil
}

// A handler in Go that has returned has given its connection back: a read
// of PHP's that comes after it, or a context of PHP's that ends after it,
// must not touch the connection's deadlines.
func TestNoReadDeadlineAfterTheHandlerReturned(t *testing.T) {
	body, client := io.Pipe()
	defer client.Close()
	w := &deadlines{ResponseRecorder: httptest.NewRecorder(), body: body}
	b := openBody(w, httptest.NewRequest("POST", "/", body))

	// A read is under way when the handler returns: it ends first.
	read := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_, err := b.read(ctx, 16)
		read <- err
	}()
	for deadline := time.Now().Add(10 * time.Second); b.mu.TryLock(); time.Sleep(time.Millisecond) {
		b.mu.Unlock() // the read has not begun
		if time.Now().After(deadline) {
			t.Fatal("the read did not begin")
		}
	}
	b.end()
	if err := soon(t, "the read to end", read); err == nil {
		t.Error("a read went on after the handler returned")
	}

	set := w.set.Load()
	cancel() // the request's context ends once the handler has returned
	gone, stop := context.WithCancel(context.Background())
	stop()
	if _, err := b.read(gone, 16); err == nil {
		t.Error("the body was read after the handler returned")
	}
	b.interrupt(false) // what a context that ends does to a read
	if got := w.set.Load(); got != set {
		t.Errorf("%d read deadlines were set after the handler returned", got-set)
	}
}

// A body that PHP did not read ends with its request.
func TestBodyThatWasNotReadEndsWithTheRequest(t *testing.T) {
	w := &deadlines{ResponseRecorder: httptest.NewRecorder()}
	b := openBody(w, httptest.NewRequest("POST", "/", strings.NewReader("unread")))
	b.end()
	if _, err := b.read(context.Background(), 16); !errors.Is(err, errBodyEnded) {
		t.Errorf("a read after the request: %v", err)
	}
}

// A request with no body has none to read, and no read to bound: net/http
// reads its connection meanwhile, to learn that the client left.
func TestNoReadDeadlineWithoutABody(t *testing.T) {
	w := &deadlines{ResponseRecorder: httptest.NewRecorder()}
	b := openBody(w, httptest.NewRequest("GET", "/", nil))
	b.end()
	if _, err := b.read(context.Background(), 16); err != io.EOF {
		t.Errorf("a read of no body ends with %v", err)
	}
	if got := w.set.Load(); got != 1 { // openBody lifts the server's own
		t.Errorf("%d read deadlines were set, want 1", got)
	}
}

// readerFunc is a body that does what the test says at each read.
type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// lastDeadline is a ResponseWriter that remembers its read deadline.
type lastDeadline struct {
	*httptest.ResponseRecorder
	at time.Time
}

func (d *lastDeadline) SetReadDeadline(at time.Time) error { d.at = at; return nil }

// A context that ends in the moment its read gets its bytes takes nothing
// of the body: the piece is PHP's, and the rest is there to be read on.
func TestPieceThatCameAsItsReadWasEnded(t *testing.T) {
	var b *bodyStream
	pieces := []string{"one", "two"}
	body := readerFunc(func(p []byte) (int, error) {
		n := copy(p, pieces[0])
		if pieces = pieces[1:]; len(pieces) == 1 {
			b.interrupt(false)
		}
		return n, nil
	})
	w := &lastDeadline{ResponseRecorder: httptest.NewRecorder()}
	b = openBody(w, httptest.NewRequest("POST", "/", body))
	for _, want := range []string{"one", "two"} {
		if got, err := b.read(context.Background(), 16); string(got) != want || err != nil {
			t.Fatalf("read %q and %v, want %q", got, err, want)
		}
		if !w.at.IsZero() {
			t.Fatalf("the deadline that ended the read is still there after %q", want)
		}
	}
}

// A request of a route with streamBody() leaves nothing behind for the next
// one on its connection, whatever its body was and however long its client
// takes to read the answer: that one's context is its own.
func TestStreamedBodyLeavesTheConnectionAsItWas(t *testing.T) {
	large := bytes.Repeat([]byte("x"), 16<<20) // more than the connection holds
	for name, c := range map[string]struct{ method, rest string }{
		"no body":            {"GET", "\r\n"},
		"a body of no bytes": {"POST", "Content-Length: 0\r\n\r\n"},
		"a body left unread": {"POST", "Content-Length: 4\r\n\r\nbody"},
		"a chunked body":     {"POST", "Transfer-Encoding: chunked\r\n\r\n4\r\nbody\r\n0\r\n\r\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var asked atomic.Int32
			php := phpFunc(func(ctx context.Context) ([]byte, func()) {
				if asked.Add(1) == 1 {
					return large, nil
				}
				if ctx.Err() != nil {
					return []byte("ended"), nil
				}
				return []byte("whole"), nil
			})
			addr, _ := serveRoute(t, Route{ID: 1, Method: c.method, Path: "/", StreamBody: true}, php, served{})
			conn := request(t, addr, c.method+" / HTTP/1.1\r\nHost: x\r\n"+c.rest)
			time.Sleep(drainTime + drainTime/4) // a client that is slow to read
			answers := bufio.NewReader(conn)
			for i, want := range []string{string(large), "whole"} {
				_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
				resp, err := http.ReadResponse(answers, nil)
				if err != nil {
					t.Fatalf("answer %d: %v", i+1, err)
				}
				if text, _ := io.ReadAll(resp.Body); string(text) != want {
					t.Errorf("answer %d has %d bytes, want %d", i+1, len(text), len(want))
				}
				if _, err := io.WriteString(conn, c.method+" / HTTP/1.1\r\nHost: x\r\nContent-Length: 0\r\n\r\n"); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// PHP answers a request of a route with streamBody() without reading the
// body that its client is still sending. The server reads what is left
// only for a moment, then closes the connection: the client cannot keep it
// by sending the rest slowly, or never.
func TestBodyLeftUnreadDoesNotKeepTheConnection(t *testing.T) {
	php := phpFunc(func(context.Context) ([]byte, func()) { return []byte("no"), nil })
	addr, returned := serveRoute(t, Route{ID: 1, Method: "POST", Path: "/", StreamBody: true}, php, served{stall: testStall})
	conn := request(t, addr, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 100000\r\n\r\nthe first bytes")
	soon(t, "the handler in Go to return", returned)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := io.ReadAll(resp.Body); string(text) != "no" {
		t.Errorf("the answer was %q", text)
	}
	// The connection is closed: a read ends without a timeout.
	if _, err := conn.Read(make([]byte, 1)); err == nil || errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
		t.Errorf("the connection was kept for a body that does not come: %v", err)
	}
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}

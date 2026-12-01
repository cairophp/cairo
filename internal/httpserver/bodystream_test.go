package httpserver

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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
	b := openBody(w, httptest.NewRequest("POST", "/", http.NoBody))
	b.end()
	if _, err := b.read(context.Background(), 16); !errors.Is(err, errBodyEnded) {
		t.Errorf("a read after the request: %v", err)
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

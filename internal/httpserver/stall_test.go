package httpserver

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// What a server writes to a client that takes nothing: the client holds it
// for the time one write has, and no longer. The servers here have no write
// timeout, as a declared server has by default.

// phpFunc is a PHP handler in Go: it gets the context of its request's call.
type phpFunc func(ctx context.Context) (body []byte, release func())

func (f phpFunc) DispatchLent(ctx context.Context, _ wire.Event) ([]byte, []byte, wire.Lent, error) {
	body, release := f(ctx)
	head := wire.AppendHeader(wire.AppendInt(nil, 200), nil)
	if release == nil {
		return head, body, nil, nil
	}
	return head, body, &loan{body, release}, nil
}

const testStall = 300 * time.Millisecond

// serveRoute serves r with php on a real connection, and returns the
// server's address with a channel that has a value for each request whose
// handler in Go has returned.
func serveRoute(t *testing.T, r Route, php Dispatcher, srv served) (addr string, returned <-chan struct{}) {
	t.Helper()
	h := routeHandler(r, php, nil, slog.New(slog.DiscardHandler), srv)
	done := make(chan struct{}, 16)
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer func() { done <- struct{}{} }()
		h.ServeHTTP(w, req)
	}))
	ts.Listener = smallBuffers{ts.Listener}
	startAsNew(ts)
	t.Cleanup(ts.Close)
	return ts.Listener.Addr().String(), done
}

// startAsNew starts ts with the connections that New gives a server.
func startAsNew(ts *httptest.Server) {
	ts.Listener, ts.Config.ConnContext = lentListener{ts.Listener}, withLentConn
	ts.Start()
}

// request sends head on a new connection, of which nothing is read.
func request(t *testing.T, addr, head string) net.Conn {
	t.Helper()
	return requestFrom(t, net.Dialer{}, addr, head)
}

func requestFrom(t *testing.T, from net.Dialer, addr, head string) net.Conn {
	t.Helper()
	conn, err := from.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := io.WriteString(conn, head); err != nil {
		t.Fatal(err)
	}
	return conn
}

// soon fails the test when c has nothing within a few seconds.
func soon[T any](t *testing.T, what string, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("not reached")
	}
}

func TestStallOfAServer(t *testing.T) {
	if got := stallOf(0); got != defaultStall {
		t.Errorf("a write has %v on a server with no write timeout, want %v", got, defaultStall)
	}
	if got := stallOf(5); got != 5*time.Second {
		t.Errorf("a write has %v on a server with a write timeout of 5 s", got)
	}
}

// PHP streams to a client that does not read: its send, which waits for
// room, fails once a write has taken the stall, and the connection is cut.
func TestStreamToAClientThatDoesNotRead(t *testing.T) {
	sends := make(chan error, 1)
	php := phpFunc(func(ctx context.Context) ([]byte, func()) {
		id, err := OpenStream(ctx, 200, nil)
		for piece := make([]byte, stallPiece); err == nil; {
			err = Send(ctx, id, piece)
		}
		sends <- err
		return nil, nil
	})
	addr, returned := serveRoute(t, Route{ID: 1, Method: "GET", Path: "/"}, php, served{stall: testStall, paced: true})
	request(t, addr, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	if err := soon(t, "the handler's send to fail", sends); err == nil {
		t.Error("the send to a client that does not read ended well")
	}
	soon(t, "the handler in Go to return", returned)
}

// A large answer is written piece by piece, each within the stall: the body
// that PHP lent is released although the client never takes it.
func TestLargeAnswerToAClientThatDoesNotRead(t *testing.T) {
	released := make(chan struct{})
	php := phpFunc(func(context.Context) ([]byte, func()) {
		return make([]byte, 64<<20), func() { close(released) }
	})
	addr, returned := serveRoute(t, Route{ID: 1, Method: "GET", Path: "/"}, php, served{stall: testStall, paced: true})
	request(t, addr, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	soon(t, "the body to be released", released)
	soon(t, "the handler in Go to return", returned)
}

// A client that reads a large answer gets all of it, however many pieces.
func TestLargeAnswerToAClientThatReads(t *testing.T) {
	const size = 5<<20 + 17
	php := phpFunc(func(context.Context) ([]byte, func()) { return make([]byte, size), nil })
	addr, _ := serveRoute(t, Route{ID: 1, Method: "GET", Path: "/"}, php, served{stall: testStall, paced: true})
	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if n, err := io.Copy(io.Discard, resp.Body); n != size || err != nil {
		t.Errorf("the client read %d of %d bytes: %v", n, size, err)
	}
}

// The time is each write's, not the answer's: a client that reads all the
// time, but needs longer for the whole of it, gets it all, on a server that
// compresses (and leaves this answer as it is) and on one that does not.
func TestLargeAnswerToAClientThatReadsSlowly(t *testing.T) {
	body := noise(1 << 20)
	php := phpFunc(func(context.Context) ([]byte, func()) { return body, func() {} })
	plain, _ := serveRoute(t, Route{ID: 1, Method: "GET", Path: "/"}, php, served{stall: testStall, paced: true})
	compressing, _ := serveCompressed(t, route(php, nil))
	for name, addr := range map[string]string{"plain": plain, "compressing": compressing} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// As over a network, and from the start: a window that closes under
			// segments of 64 KiB opens again only at one of TCP's probes, which
			// can come later than the stall.
			from := net.Dialer{Control: func(_, _ string, raw syscall.RawConn) error {
				return raw.Control(func(fd uintptr) {
					_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_MAXSEG, 1400)
					_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 32<<10)
				})
			}}
			conn := requestFrom(t, from, addr, "GET / HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
			got, piece := 0, make([]byte, 32<<10)
			for {
				time.Sleep(testStall / 10)
				n, err := conn.Read(piece)
				if got += n; err != nil {
					break
				}
			}
			if got < len(body) {
				t.Errorf("%d bytes came, of a body of %d", got, len(body))
			}
		})
	}
}

// A listener of topics that does not keep up is dropped. Its handler in Go
// returns then, and the writer of its events must be done with the
// connection before that: under the race detector this fails otherwise.
func TestTopicsListenerThatDoesNotRead(t *testing.T) {
	const topic = "t.stalled"
	answer := make(chan *topicsAnswer, 1)
	php := phpFunc(func(ctx context.Context) ([]byte, func()) {
		if err := ListenTopics(ctx, []string{topic}, nil, 0); err != nil {
			t.Error(err)
		}
		ev, _ := exchangeOf(ctx)
		answer <- ev.began.(*topicsAnswer)
		return nil, nil
	})
	addr, returned := serveRoute(t, Route{ID: 1, Method: "GET", Path: "/"}, php, served{stall: time.Minute, paced: true})
	request(t, addr, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	listening := soon(t, "PHP to answer with topics", answer)
	for deadline := time.Now().Add(10 * time.Second); listeners(topic) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("nobody listens")
		}
	}
	// Until the connection and the listener's queue hold no more.
	data := make([]byte, 64<<10)
	for deadline := time.Now().Add(10 * time.Second); listeners(topic) > 0; {
		if time.Now().After(deadline) {
			t.Fatal("the listener that reads nothing was not dropped")
		}
		if _, err := Publish(context.Background(), topic, data, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	soon(t, "the handler in Go to return", returned)
	if !listening.slow {
		t.Error("the listener did not end as one that was too slow")
	}
}

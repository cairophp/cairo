package httpserver

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// socketPHP is a handler that makes its client a WebSocket, hands the
// socket's id to the test and runs serve with it.
func socketPHP(t *testing.T, ids chan<- int64, serve func(ctx context.Context, id int64)) phpFunc {
	return func(ctx context.Context) ([]byte, func()) {
		id, _, err := OpenSocket(ctx, SocketOptions{}, slog.New(slog.DiscardHandler))
		if err != nil || id == 0 {
			t.Errorf("the handshake: socket %d, %v", id, err)
			return nil, nil
		}
		ids <- id
		serve(ctx, id)
		return nil, nil
	}
}

func dialSocket(t *testing.T, addr string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws://"+addr+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// A text message is UTF-8. One that is not never reaches PHP: the
// connection ends with status 1007, as RFC 6455 asks.
func TestSocketTextThatIsNotUTF8(t *testing.T) {
	type taken struct {
		msg  []byte
		over bool
	}
	ids, got := make(chan int64, 1), make(chan taken, 4)
	php := socketPHP(t, ids, func(ctx context.Context, id int64) {
		for {
			msg, over := TakeSocket(id)
			if msg == nil && !over {
				if WaitSocket(ctx, id) != nil {
					return
				}
				continue
			}
			got <- taken{msg, over}
			if over {
				return
			}
		}
	})
	addr, returned := serveRoute(t, Route{ID: 1, Method: "GET", Path: "/"}, php, served{stall: testStall})
	conn := dialSocket(t, addr)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := conn.Write(ctx, websocket.MessageText, []byte("né")); err != nil {
		t.Fatal(err)
	}
	if m := soon(t, "PHP to take the text", got); string(m.msg[1:]) != "né" {
		t.Fatalf("PHP took %q", m.msg)
	}
	// Binary messages are any bytes.
	if err := conn.Write(ctx, websocket.MessageBinary, []byte{0xff, 0xfe}); err != nil {
		t.Fatal(err)
	}
	if m := soon(t, "PHP to take the bytes", got); !IsBinary(m.msg) || len(m.msg) != 3 {
		t.Fatalf("PHP took %q", m.msg)
	}
	if err := conn.Write(ctx, websocket.MessageText, []byte{'a', 0xff, 'b'}); err != nil {
		t.Fatal(err)
	}
	_, _, err := conn.Read(ctx)
	if code := websocket.CloseStatus(err); code != websocket.StatusInvalidFramePayloadData {
		t.Errorf("the client's connection ended with %v, want status 1007", err)
	}
	if m := soon(t, "PHP to learn that the socket is over", got); m.msg != nil || !m.over {
		t.Errorf("PHP took %q of a text that is not UTF-8", m.msg)
	}
	soon(t, "the handler in Go to return", returned)
}

// PHP closes a socket whose client reads nothing of what was sent: the
// close waits no longer than its own context lasts, whatever a write has.
func TestSocketCloseForAClientThatDoesNotRead(t *testing.T) {
	ids, closed := make(chan int64, 1), make(chan time.Duration, 1)
	php := socketPHP(t, ids, func(_ context.Context, id int64) {
		for msg := Message(true, make([]byte, 1<<20)); ; {
			if queued, err := TrySendSocket(id, msg); !queued || err != nil {
				break // the writer is held and the queue is full
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), testStall)
		defer cancel()
		start := time.Now()
		CloseSocket(ctx, id, 1000, "")
		closed <- time.Since(start)
	})
	addr, returned := serveRoute(t, Route{ID: 1, Method: "GET", Path: "/"}, php, served{stall: time.Minute})
	dialSocket(t, addr)
	if took := soon(t, "PHP's close to return", closed); took > 5*time.Second {
		t.Errorf("the close took %v", took)
	}
	soon(t, "the handler in Go to return", returned)
}

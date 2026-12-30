package httpserver

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// serveUntilStopped sends one request to a server whose handler runs begin
// once the server has begun to stop, and returns how long the stop took.
func serveUntilStopped(t *testing.T, client func(addr string), begin func(ctx context.Context) error) time.Duration {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	started, begun, failed := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	php := phpFunc(func(ctx context.Context) ([]byte, func()) {
		close(started)
		<-begun
		failed <- begin(ctx)
		return nil, func() {}
	})
	s, err := New(Declaration{Listen: "127.0.0.1:0", Routes: []Route{{ID: 1, Method: "GET", Path: "/"}}}, php, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve() }()
	go client(s.Addr())
	soon(t, "the request", started)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	stopped := make(chan error, 1)
	since := time.Now()
	go func() { stopped <- s.Shutdown(ctx) }()
	for !s.intake.stopping.now() {
		time.Sleep(time.Millisecond) // the stop is announced on a goroutine of net/http's
	}
	close(begun)
	if err := <-stopped; err != nil {
		t.Errorf("the server did not stop by itself: %v", err)
	}
	took := time.Since(since)
	if err := soon(t, "the handler", failed); err != nil {
		t.Error(err)
	}
	return took
}

// The stop says that it has begun and then goes through the streams: one that
// begins in between has its time as any that begins later.
func TestAStreamThatBeginsAsTheStopDoes(t *testing.T) {
	s := &stopping{}
	s.begun.Store(true)
	ev := &event{Context: context.Background(), w: httptest.NewRecorder(), stops: s}
	id, err := OpenStream(ev, 200, nil)
	if err != nil {
		t.Fatal(err)
	}
	stopStreams()
	if err := Send(ev, id, []byte("a")); err != nil {
		t.Errorf("the first piece: %v", err)
	}
}

func readAnswer(answer *string) func(addr string) {
	return func(addr string) {
		if resp, err := http.Get("http://" + addr + "/"); err == nil {
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			*answer = string(b)
		}
	}
}

// A request that is in flight as the server begins to stop can still begin
// what has no end of its own. That does not hold the stop until its grace
// time is over.
func TestWhatBeginsWhileTheServerStops(t *testing.T) {
	t.Run("a short stream is sent whole", func(t *testing.T) {
		t.Parallel()
		var answer string
		read := make(chan struct{})
		serveUntilStopped(t, func(addr string) { readAnswer(&answer)(addr); close(read) }, func(ctx context.Context) error {
			id, err := OpenStream(ctx, 200, nil)
			for _, piece := range []string{"a", "b", "c"} {
				if err == nil {
					time.Sleep(50 * time.Millisecond)
					err = Send(ctx, id, []byte(piece))
				}
			}
			return err
		})
		if soon(t, "the answer", read); answer != "abc" {
			t.Errorf("the client got %q, want abc", answer)
		}
	})
	t.Run("a stream with no end", func(t *testing.T) {
		t.Parallel()
		var answer string
		took := serveUntilStopped(t, readAnswer(&answer), func(ctx context.Context) error {
			id, err := OpenStream(ctx, 200, nil)
			if err != nil {
				return err
			}
			for Send(ctx, id, []byte("x")) == nil {
				time.Sleep(20 * time.Millisecond)
			}
			return nil
		})
		if took > lateStream+3*time.Second {
			t.Errorf("the stop took %v", took)
		}
	})
	t.Run("a WebSocket", func(t *testing.T) {
		t.Parallel()
		status := make(chan websocket.StatusCode, 1)
		serveUntilStopped(t, func(addr string) {
			conn, _, err := websocket.Dial(context.Background(), "ws://"+addr+"/", nil)
			if err == nil {
				_, _, err = conn.Read(context.Background())
			}
			status <- websocket.CloseStatus(err)
		}, func(ctx context.Context) error {
			id, _, err := OpenSocket(ctx, SocketOptions{}, slog.New(slog.DiscardHandler))
			if err != nil {
				return err
			}
			return WaitSocket(ctx, id) // until the client has gone
		})
		if got := soon(t, "the client's end", status); got != websocket.StatusGoingAway {
			t.Errorf("the client was told %d, want 1001", got)
		}
	})
	t.Run("the events of topics", func(t *testing.T) {
		t.Parallel()
		var answer string
		took := serveUntilStopped(t, readAnswer(&answer), func(ctx context.Context) error {
			return ListenTopics(ctx, []string{"news"}, nil, time.Minute)
		})
		if took > 5*time.Second {
			t.Errorf("the stop took %v", took)
		}
	})
}

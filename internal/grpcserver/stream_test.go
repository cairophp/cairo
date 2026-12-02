package grpcserver

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/cairophp/cairo/internal/wire"
)

// replier stands for a PHP handler of a server-streaming method: it sends
// count replies of 32 KiB and returns, or with waits as many as it can
// until one is refused.
type replier struct {
	waits bool
	count int32
	sent  atomic.Int32
	ended chan error // how the handler's last send ended
	st    atomic.Pointer[activeStream]
}

func (p *replier) Dispatch(ctx context.Context, ev wire.Event) (meta, body []byte, err error) {
	e := ev.(*event)
	text := protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), bytes.Repeat([]byte{'x'}, 32<<10))
	st, _ := streams.Load(e.Stream)
	p.st.Store(st.(*activeStream))
	reply, err := p.st.Load().method.out.ToPHP(nil, text)
	if err != nil {
		return nil, nil, err
	}
	for err == nil && (p.waits || p.sent.Load() < p.count) {
		var queued bool
		if queued, err = StreamTrySend(e.Stream, reply); err == nil && !queued {
			err = StreamSend(ctx, e.Stream, reply)
		}
		p.sent.Add(1)
	}
	p.ended <- err
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	return []byte{1, 0, 0, 0, 0}, nil, nil // OK
}

// dial starts a server whose PHP is php, with reflection as said, and
// returns a client's connection to it.
func dial(t *testing.T, php Dispatcher, reflection bool) *grpc.ClientConn {
	t.Helper()
	return dialLogging(t, php, reflection, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// dialLogging is dial with the server's logger.
func dialLogging(t *testing.T, php Dispatcher, reflection bool, log *slog.Logger) *grpc.ClientConn {
	t.Helper()
	srv, err := New(Declaration{
		Listen:     "127.0.0.1:0",
		Protos:     []string{"../../examples/greeter/proto/helloworld.proto"},
		Services:   []Service{{ID: 1, Name: "helloworld.Greeter"}},
		Reflection: reflection,
	}, php, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	// Windows of a set size: the client takes 64 KiB that it does not read.
	conn, err := grpc.NewClient(srv.Addr(), grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithInitialWindowSize(64<<10), grpc.WithInitialConnWindowSize(64<<10))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
		srv.grpc.Stop()
	})
	return conn
}

// countUp opens a server-streaming call on conn, and returns the client's
// stream, of which nothing is read yet.
func countUp(t *testing.T, conn *grpc.ClientConn) grpc.ClientStream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cs, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, "/helloworld.Greeter/CountUp", grpc.ForceCodecV2(NewCodec()))
	if err != nil {
		t.Fatal(err)
	}
	if err := cs.SendMsg(&Frame{}); err != nil {
		t.Fatal(err)
	}
	if err := cs.CloseSend(); err != nil {
		t.Fatal(err)
	}
	return cs
}

// within fails the test when what does not come within a few seconds.
func within[T any](t *testing.T, what string, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("not reached")
	}
}

// drain reads the stream to its end and returns the status it ended with.
func drain(cs grpc.ClientStream) error {
	for {
		if err := cs.RecvMsg(&Frame{}); err != nil {
			return err
		}
	}
}

// A client that takes no reply is given up after the time one reply has to
// be written: the handler's send, which waited for room, ends with the
// call's context, and the call ends with a status that says so. grpc-go's
// own write of a reply has no limit of time.
func TestStreamOfAClientThatDoesNotRead(t *testing.T) {
	defer func(d time.Duration) { replyStall = d }(replyStall)
	replyStall = 200 * time.Millisecond

	t.Run("the handler waits to send", func(t *testing.T) {
		php := &replier{waits: true, ended: make(chan error, 1)}
		cs := countUp(t, dial(t, php, false))
		if err := within(t, "the handler's send to end", php.ended); status.Code(err) != codes.Canceled {
			t.Errorf("the send that waited ended with %v, want CANCELLED", err)
		}
		if err := drain(cs); status.Code(err) != codes.Canceled {
			t.Errorf("the call ended with %v, want CANCELLED", err)
		}
	})
	t.Run("the handler has returned", func(t *testing.T) {
		php := &replier{count: 32, ended: make(chan error, 1)}
		cs := countUp(t, dial(t, php, false))
		if err := within(t, "the handler to return", php.ended); err != nil {
			t.Fatalf("the handler's sends: %v", err)
		}
		// The replies wait in the queue for a client that takes 64 KiB.
		for deadline := time.Now().Add(10 * time.Second); php.st.Load().sends.Err() == nil; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the client was not given up")
			}
		}
		if err := drain(cs); status.Code(err) != codes.Canceled {
			t.Errorf("the call ended with %v, want CANCELLED", err)
		}
	})
}

// A client that reads gets every reply, and then the status of the call.
func TestStreamOfAClientThatReads(t *testing.T) {
	php := &replier{count: 200, ended: make(chan error, 1)}
	cs := countUp(t, dial(t, php, false))
	got := 0
	var err error
	for err == nil {
		if err = cs.RecvMsg(&Frame{}); err == nil {
			got++
		}
	}
	if err != io.EOF || got != 200 {
		t.Errorf("the client got %d of 200 replies and %v", got, err)
	}
}

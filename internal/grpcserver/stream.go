package grpcserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/cairophp/cairo/internal/duplex"
	"github.com/cairophp/cairo/internal/wire"
)

// Streaming handlers: while PHP runs a streaming method, its gRPC stream is
// kept here under an id; PHP's Cairo\Grpc\ServerStream reaches it through
// StreamRecv and StreamSend (Go operations run on the handler fiber's
// goroutine, or on an async() task's).

type activeStream struct {
	ss     grpc.ServerStream
	method method

	// The client's messages are read ahead of PHP, from its first recv.
	readOnce sync.Once
	ahead    *duplex.ReadAhead[wire.Raw]

	// Replies wait here for their writer, so that the client gets them
	// in order and before the call's status.
	sends *duplex.SendQueue
	stall *time.Timer        // runs while the writer writes a reply
	end   context.CancelFunc // ends the call
	log   *slog.Logger
}

// replyStall is how long the writing of one reply may take. grpc-go's
// write waits for the client's flow-control window with no limit of time,
// and nothing ends it but the end of the stream. A client that takes
// nothing for this long has stopped reading: it would hold the call, the
// replies queued for it and, while the handler waits to send, its fiber.
var replyStall = 60 * time.Second

var (
	streams      sync.Map // int64 -> *activeStream
	nextStreamID atomic.Int64
)

// openStream keeps ss for PHP's handler; end ends the handler's call.
func openStream(ss grpc.ServerStream, m method, end context.CancelFunc, log *slog.Logger) int64 {
	id := nextStreamID.Add(1)
	st := &activeStream{ss: ss, method: m, end: end, log: log}
	st.sends = duplex.NewSendQueue(st.write, nil)
	streams.Store(id, st)
	return id
}

// write sends one reply, on the queue's one goroutine.
func (st *activeStream) write(reply []byte) error {
	if st.stall == nil {
		st.stall = time.AfterFunc(replyStall, st.giveUp)
	} else {
		st.stall.Reset(replyStall)
	}
	defer st.stall.Stop()
	return st.ss.SendMsg(&Frame{reply})
}

// giveUp ends the call of a client that does not read: the handler's
// context ends, nothing waits for the writer any more, and the write it is
// in ends when the handler in Go returns and grpc-go ends the stream.
func (st *activeStream) giveUp() {
	st.sends.Stop()
	st.end()
}

// closeStream waits until the queued replies are written, so they reach the
// client before the call's status. It reports whether the client was given
// up instead, with replies that it never took.
func closeStream(id int64) (gaveUp bool) {
	v, ok := streams.LoadAndDelete(id)
	if !ok {
		return false
	}
	// A reply that could not be written has nobody to tell: its client
	// is gone.
	return errors.Is(v.(*activeStream).sends.Close(), duplex.ErrStopped)
}

// ErrStreamClosed is returned for a stream whose handler has returned.
var ErrStreamClosed = duplex.ErrClosed

// CtxStatus is err as a gRPC status when it is how a context ended, which
// is what the queues of a stream return for a caller that stopped waiting.
func CtxStatus(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	return err
}

// errGaveUp is what a handler's send gets once its client was given up.
var errGaveUp = status.Error(codes.Canceled, "the client did not read the replies")

// sendStatus is the error of a stream's queue as the handler gets it.
func sendStatus(err error) error {
	if errors.Is(err, duplex.ErrStopped) {
		return errGaveUp
	}
	return CtxStatus(err)
}

// StreamRecv returns the client's messages that have arrived, each as PHP's
// array for it, and waits for the first when there is none; eof is true when
// the client has finished sending and all were taken.
func StreamRecv(ctx context.Context, id int64) (msgs []wire.Raw, eof bool, err error) {
	v, ok := streams.Load(id)
	if !ok {
		return nil, false, ErrStreamClosed
	}
	st := v.(*activeStream)
	if !st.method.desc.IsStreamingClient() {
		return nil, false, errors.New("only client-streaming and bidirectional methods receive from the stream")
	}
	st.readOnce.Do(func() { st.ahead = duplex.NewReadAhead(st.ss.Context(), st.recv) })
	msgs, err = st.ahead.Take(ctx)
	if errors.Is(err, io.EOF) {
		return nil, true, nil
	}
	return msgs, false, CtxStatus(err)
}

func (st *activeStream) recv() (wire.Raw, error) {
	var in Frame
	if err := st.ss.RecvMsg(&in); err != nil {
		return nil, err
	}
	return st.method.in.ToPHP(nil, in.Data)
}

// StreamSend queues one reply, PHP's array for it, waiting for room in the
// queue until ctx ends, which is the call's: its deadline bounds the wait
// for a client that reads slowly.
func StreamSend(ctx context.Context, id int64, msg wire.Raw) error {
	st, out, err := sendable(id, msg)
	if err != nil {
		return err
	}
	return sendStatus(st.sends.Put(ctx, out))
}

// StreamTrySend queues one reply if there is room, without waiting; queued
// is false when the queue is full and the caller should use StreamSend.
func StreamTrySend(id int64, msg wire.Raw) (queued bool, err error) {
	st, out, err := sendable(id, msg)
	if err != nil {
		return false, err
	}
	queued, err = st.sends.TryPut(out)
	return queued, sendStatus(err)
}

// sendable returns the encoding of msg, a reply of stream id.
func sendable(id int64, msg wire.Raw) (*activeStream, []byte, error) {
	v, ok := streams.Load(id)
	if !ok {
		return nil, nil, ErrStreamClosed
	}
	st := v.(*activeStream)
	if !st.method.desc.IsStreamingServer() {
		return nil, nil, errors.New("a client-streaming method replies by returning its message")
	}
	if err := st.sends.Err(); err != nil {
		return nil, nil, sendStatus(err)
	}
	out, err := st.method.out.FromPHP(msg)
	if err != nil {
		// The handler's exception is the caller's to read when nothing
		// catches it: what was wrong with the message is for the log.
		st.log.Error("php sent a message that does not match the proto", "method", string(st.method.desc.FullName()), "err", err)
		return nil, nil, status.Errorf(codes.Internal, "invalid %s", st.method.desc.Output().FullName())
	}
	return st, out, nil
}

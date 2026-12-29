package sapi

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/duplex"
	"github.com/cairophp/cairo/internal/grpcserver"
	"github.com/cairophp/cairo/internal/wire"
)

// Streaming gRPC from PHP. Server side: Cairo\Grpc\ServerStream reads and
// writes the stream of the method PHP is serving (grpcserver keeps it).
// Client side: Cairo\Grpc\ClientStream drives a grpc.ClientStream kept here.

type grpcStreamRequest struct {
	grpcCallRequest
	ID    int64  `json:"id"`
	Owner uint64 `json:"owner"` // of the stream that is opened: see owned.go
}

// grpcServerStreamRequest is what a server's stream is asked: the reply to
// send stays PHP's array, which grpcserver converts.
type grpcServerStreamRequest struct {
	ID      int64    `json:"id"`
	Message wire.Raw `json:"message"`
}

type clientStream struct {
	cs      grpc.ClientStream
	method  *grpcMethod
	cancel  context.CancelFunc
	release func() // from its owner

	// The requests wait here for their writer, in the order PHP sent them.
	sends *duplex.SendQueue

	// The replies are read ahead of PHP, from its first recv.
	readOnce sync.Once
	ahead    *duplex.ReadAhead[wire.Raw]
}

var (
	clientStreams sync.Map // int64 -> *clientStream
	clientNextID  atomic.Int64
)

func init() {
	registerPHP("grpc.php")
	registerPHP("grpc_service.php")
	registerAnswering(core.RegisterTakingOp, "grpc.server.recv", grpcServerRecv)
	registerAnswering(core.RegisterOp, "grpc.server.send", grpcServerSend)
	registerAnswering(core.RegisterTakingOp, "grpc.stream.open", grpcStreamOpen)
	registerAnswering(core.RegisterOp, "grpc.stream.send", grpcStreamSend)
	registerAnswering(core.RegisterOp, "grpc.stream.closeSend", grpcStreamCloseSend)
	registerAnswering(core.RegisterTakingOp, "grpc.stream.recv", grpcStreamRecv)
	registerAnswering(core.RegisterOp, "grpc.stream.close", grpcStreamClose)
}

// registerAnswering registers fn, whose answer says itself what failed. An
// end of the caller's context is told as that and not as a status, but only
// where fn has nothing for PHP: messages that a recv took are nowhere else.
func registerAnswering[Request any](register func(string, core.GoOp), name string, fn func(context.Context, Request) map[string]any) {
	register(name, func(ctx context.Context, payload []byte) (any, error) {
		var req Request
		if err := wire.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		res := fn(ctx, req)
		if err := ctx.Err(); err != nil && res["ok"] != true {
			return nil, err
		}
		return res, nil
	})
}

func grpcStatusFail(err error) map[string]any {
	st := status.Convert(err)
	return grpcFail(int(st.Code()), st.Message())
}

func grpcServerRecv(ctx context.Context, req grpcServerStreamRequest) map[string]any {
	msgs, eof, err := grpcserver.StreamRecv(ctx, req.ID)
	if err != nil {
		return grpcStatusFail(err)
	}
	if eof {
		return map[string]any{"ok": true, "eof": true}
	}
	return map[string]any{"ok": true, "messages": msgs}
}

func grpcServerSend(ctx context.Context, req grpcServerStreamRequest) map[string]any {
	if err := grpcserver.StreamSend(ctx, req.ID, req.Message); err != nil {
		return grpcStatusFail(err)
	}
	return map[string]any{"ok": true}
}

// grpcStreamOpen starts a streaming call. The stream is not tied to the
// opening fiber (an async() task may hand it on), but keeps the request's
// deadline, and its own timeout when one is given.
func grpcStreamOpen(ctx context.Context, req grpcStreamRequest) map[string]any {
	m, fail := grpcMethodOf(&req.grpcCallRequest)
	if fail != nil {
		return fail
	}
	md := m.desc
	conn, err := grpcConn(req.Target, req.TLS)
	if err != nil {
		return grpcFail(14, err.Error())
	}
	sctx := context.WithoutCancel(ctx)
	var cancel context.CancelFunc
	if dl, ok := ctx.Deadline(); ok {
		sctx, cancel = context.WithDeadline(sctx, dl)
	} else {
		sctx, cancel = context.WithCancel(sctx)
	}
	if req.Timeout > 0 {
		var c2 context.CancelFunc
		sctx, c2 = context.WithTimeout(sctx, wire.Seconds(req.Timeout))
		prev := cancel
		cancel = func() { c2(); prev() }
	}
	if len(req.Metadata) > 0 {
		sctx = metadata.NewOutgoingContext(sctx, metadata.MD(lowerKeys(req.Metadata)))
	}
	cs, err := conn.NewStream(sctx, &grpc.StreamDesc{ServerStreams: md.IsStreamingServer(), ClientStreams: md.IsStreamingClient()}, m.path)
	if err != nil {
		cancel()
		return grpcStatusFail(err)
	}
	id := clientNextID.Add(1)
	sends := duplex.NewSendQueue(func(in []byte) error { return cs.SendMsg(&grpcserver.Frame{Data: in}) }, nil)
	st := &clientStream{cs: cs, method: m, cancel: cancel, sends: sends}
	clientStreams.Store(id, st)
	var ok bool
	if st.release, ok = own(req.Owner, func() { st.close(id) }); !ok {
		return grpcFail(1, "the stream is closed") // CANCELLED
	}
	return map[string]any{"ok": true, "id": id}
}

func loadClientStream(id int64) (*clientStream, map[string]any) {
	v, ok := clientStreams.Load(id)
	if !ok {
		return nil, grpcFail(1, "the stream is closed") // CANCELLED
	}
	return v.(*clientStream), nil
}

// trySend queues one request of stream id if the queue has room, without
// waiting. It runs on the PHP thread (goGrpcClientSend).
func (st *clientStream) trySend(msg wire.Raw) (queued bool, err error) {
	in, err := st.method.request(msg)
	if err != nil {
		return false, err
	}
	queued, err = st.sends.TryPut(in)
	return queued || sendEnded(err), sent(err)
}

// A write that failed with io.EOF means the server ended the call: its
// status comes with the next recv, and what PHP still sends goes nowhere.
func sendEnded(err error) bool { return errors.Is(err, io.EOF) }

func sent(err error) error {
	if sendEnded(err) {
		return nil
	}
	return err
}

// grpcStreamSend queues one request, waiting for room in the queue. If the
// calling fiber's context ends while it waits (the request was cancelled or
// ran out of time), its stream ends with it.
func grpcStreamSend(ctx context.Context, req grpcStreamRequest) map[string]any {
	st, fail := loadClientStream(req.ID)
	if fail != nil {
		return fail
	}
	in, err := st.method.request(req.Message)
	if err == nil {
		err = grpcserver.CtxStatus(sent(st.sends.Put(ctx, in)))
	}
	if err != nil {
		if ctx.Err() != nil {
			st.cancel()
		}
		return grpcStatusFail(err)
	}
	return map[string]any{"ok": true}
}

// grpcStreamCloseSend returns once the requests that were queued are
// written, with the status of one that could not be.
func grpcStreamCloseSend(ctx context.Context, req grpcStreamRequest) map[string]any {
	st, fail := loadClientStream(req.ID)
	if fail != nil {
		return fail
	}
	stop := context.AfterFunc(ctx, st.cancel) // a writer that waits on a cancelled request's stream
	defer stop()
	if err := sent(st.sends.Close()); err != nil {
		return grpcStatusFail(err)
	}
	if err := st.cs.CloseSend(); err != nil {
		return grpcStatusFail(err)
	}
	return map[string]any{"ok": true}
}

// grpcStreamRecv returns the replies that have arrived, waiting for the
// first when there is none. Once all are taken, a successful call returns
// "eof" with the headers and trailers, and a failed call its status.
func grpcStreamRecv(ctx context.Context, req grpcStreamRequest) map[string]any {
	st, fail := loadClientStream(req.ID)
	if fail != nil {
		return fail
	}
	st.readOnce.Do(func() { st.ahead = duplex.NewReadAhead(st.cs.Context(), st.recv) })
	msgs, err := st.ahead.Take(ctx)
	err = grpcserver.CtxStatus(err)
	switch {
	case err == nil:
		return map[string]any{"ok": true, "messages": msgs}
	case errors.Is(err, io.EOF):
		header, _ := st.cs.Header()
		return map[string]any{"ok": true, "eof": true, "headers": mdMap(header), "trailers": mdMap(st.cs.Trailer())}
	case ctx.Err() != nil:
		// The request was cancelled or ran out of time while it waited:
		// its stream ends with it.
		st.cancel()
	}
	return grpcStatusFail(err)
}

func (st *clientStream) recv() (wire.Raw, error) {
	var out grpcserver.Frame
	if err := st.cs.RecvMsg(&out); err != nil {
		return nil, err
	}
	return st.method.reply(out.Data)
}

func grpcStreamClose(_ context.Context, req grpcStreamRequest) map[string]any {
	if v, ok := clientStreams.Load(req.ID); ok {
		st := v.(*clientStream)
		st.release()
		st.close(req.ID)
	}
	return map[string]any{"ok": true}
}

func (st *clientStream) close(id int64) {
	clientStreams.Delete(id)
	st.cancel()
	_ = st.sends.Close() // ends the writer; what it had left has no stream to go to
}

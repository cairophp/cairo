package test

import (
	"bytes"
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/dynamicpb"
)

// nestedKinds is a kinds.All inside itself, depth times.
func nestedKinds(depth int) []byte {
	var data []byte
	for i := range depth {
		data = protowire.AppendBytes(protowire.AppendTag(nil, 18, protowire.BytesType), data)              // f_self
		data = protowire.AppendVarint(protowire.AppendTag(data, 3, protowire.VarintType), uint64(depth-i)) // f_int32
	}
	return data
}

// kindsLimits are messages that a PHP thread is not given: one whose array
// would take too much of its memory, and one nested deeper than PHP decodes.
var kindsLimits = map[string][]byte{
	"100,000 empty messages": bytes.Repeat(protowire.AppendBytes(protowire.AppendTag(nil, 33, protowire.BytesType), nil), 100_000),
	"600 nested messages":    nestedKinds(600),
}

// echoKinds sends data through Echo and through an EchoEach stream and
// returns how each call ended, with the reply of the unary one. A reply of
// more than 63 nested messages is deeper than the binary form goes, and one
// that send() refuses in PHP: that ends the stream's call and nothing else,
// and is no error here, because the message had arrived.
func echoKinds(ctx context.Context, t *testing.T, conn *grpc.ClientConn, data []byte, replyDepth int) (reply []byte, unary, stream error) {
	t.Helper()
	raw := grpc.ForceCodecV2(bytesCodec{})
	unary = conn.Invoke(ctx, "/kinds.Kinds/Echo", &data, &reply, raw)
	each, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true, ClientStreams: true}, "/kinds.Kinds/EchoEach", raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := each.SendMsg(&data); err != nil {
		t.Fatal(err)
	}
	var streamed []byte
	stream = each.RecvMsg(&streamed)
	if stream == nil && !bytes.Equal(streamed, reply) {
		t.Errorf("the stream's reply of %d bytes is not the unary call's of %d", len(streamed), len(reply))
	}
	if replyDepth > 63 && status.Convert(stream).Message() == "internal error" {
		stream = nil
	}
	return reply, unary, stream
}

// A message at any depth around the one where the binary form ends crosses
// to PHP and back, as the request of a call and as a message of a stream:
// what Go wraps a message in on its way must not be what makes it too deep.
// And a message that PHP is not given ends its own call with
// RESOURCE_EXHAUSTED, while the server goes on.
func TestGRPCMessageLimits(t *testing.T) {
	conn, svc := startKinds(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	all := svc.Methods().ByName("Echo").Input()
	same := func(a, b []byte) bool {
		x, y := dynamicpb.NewMessage(all), dynamicpb.NewMessage(all)
		return proto.Unmarshal(a, x) == nil && proto.Unmarshal(b, y) == nil && proto.Equal(x, y)
	}
	for depth := 56; depth <= 68; depth++ {
		data := nestedKinds(depth)
		reply, unary, stream := echoKinds(ctx, t, conn, data, depth)
		if unary != nil || stream != nil || !same(data, reply) {
			t.Fatalf("%d nested messages: unary %v, stream %v", depth, unary, stream)
		}
	}
	for name, data := range kindsLimits {
		_, unary, stream := echoKinds(ctx, t, conn, data, 0)
		if status.Code(unary) != codes.ResourceExhausted || status.Code(stream) != codes.ResourceExhausted {
			t.Errorf("%s: unary %v, stream %v, want RESOURCE_EXHAUSTED", name, unary, stream)
		}
	}
	data := nestedKinds(3)
	if reply, unary, stream := echoKinds(ctx, t, conn, data, 3); unary != nil || stream != nil || !same(data, reply) {
		t.Fatalf("after the refused messages: unary %v, stream %v", unary, stream)
	}
}

// The same for the replies of a server that PHP calls: a reply at any depth
// comes back, and one that PHP is not given ends the call that PHP made.
func TestGRPCClientReplyLimits(t *testing.T) {
	var reply atomic.Pointer[[]byte]
	upstream := grpc.NewServer(grpc.ForceServerCodecV2(bytesCodec{}), grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		for {
			var request []byte
			if err := stream.RecvMsg(&request); err != nil {
				return nil // the client has sent all
			}
			if err := stream.SendMsg(reply.Load()); err != nil {
				return err
			}
		}
	}))
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = upstream.Serve(lis) }()
	t.Cleanup(upstream.Stop)

	conn, svc := startKinds(t, lis.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	all := svc.Methods().ByName("Echo").Input()
	request := nestedKinds(1)
	for depth := 56; depth <= 68; depth++ {
		data := nestedKinds(depth)
		reply.Store(&data)
		got, unary, stream := echoKinds(ctx, t, conn, request, depth)
		x, y := dynamicpb.NewMessage(all), dynamicpb.NewMessage(all)
		if unary != nil || stream != nil || proto.Unmarshal(data, x) != nil || proto.Unmarshal(got, y) != nil || !proto.Equal(x, y) {
			t.Fatalf("a reply of %d nested messages: unary %v, stream %v", depth, unary, stream)
		}
	}
	for name, data := range kindsLimits {
		reply.Store(&data)
		_, unary, stream := echoKinds(ctx, t, conn, request, 0)
		if status.Code(unary) != codes.ResourceExhausted || status.Code(stream) != codes.ResourceExhausted {
			t.Errorf("a reply of %s: unary %v, stream %v, want RESOURCE_EXHAUSTED", name, unary, stream)
		}
	}
	reply.Store(&request)
	if _, unary, stream := echoKinds(ctx, t, conn, request, 1); unary != nil || stream != nil {
		t.Fatalf("after the refused replies: unary %v, stream %v", unary, stream)
	}
}

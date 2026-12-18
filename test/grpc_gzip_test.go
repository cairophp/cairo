package test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	_ "google.golang.org/grpc/encoding/gzip" // the client's compressor
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// A request that is small compressed and large decompressed is refused by
// its decompressed size: the server takes gzip, and stops at the largest
// message it receives (4 MiB) instead of filling memory with it.
func TestGzipBombIsRefusedByItsSize(t *testing.T) {
	g := newGreeter(t)
	md := g.svc.Methods().ByName("SayHello")
	in := dynamicpb.NewMessage(md.Input())
	in.Set(md.Input().Fields().ByName("name"), protoreflect.ValueOfString(strings.Repeat("a", 64<<20)))
	out := dynamicpb.NewMessage(md.Output())
	err := g.conn.Invoke(context.Background(), "/helloworld.Greeter/SayHello", in, out, grpc.UseCompressor("gzip"))
	if status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("64 MiB of a gzip'd name: %v, want ResourceExhausted", err)
	}
	// The server is there for the next call.
	small := dynamicpb.NewMessage(md.Input())
	small.Set(md.Input().Fields().ByName("name"), protoreflect.ValueOfString("x"))
	if err := g.conn.Invoke(context.Background(), "/helloworld.Greeter/SayHello", small, dynamicpb.NewMessage(md.Output())); err != nil {
		t.Fatalf("a call after it: %v", err)
	}
}

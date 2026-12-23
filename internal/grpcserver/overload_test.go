package grpcserver

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/cairophp/cairo/internal/wire"
)

// refusing is an engine under overload: every call waited too long for a
// PHP thread and was not run.
type refusing struct{}

func (refusing) Dispatch(context.Context, wire.Event) ([]byte, []byte, error) {
	return nil, nil, refused{}
}

type refused struct{}

func (refused) Error() string    { return "cairo: the request waited too long for a PHP thread" }
func (refused) Overloaded() bool { return true }

// A call that the engine refused under overload ends with UNAVAILABLE, as
// an HTTP request gets a 503: the caller may try again, and it is told
// nothing of the engine.
func TestOverloadedCallIsUnavailable(t *testing.T) {
	conn := dial(t, refusing{}, false)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := conn.Invoke(ctx, "/helloworld.Greeter/SayHello", &Frame{}, &Frame{}, grpc.ForceCodecV2(NewCodec()))
	if st := status.Convert(err); st.Code() != codes.Unavailable || st.Message() != "the server is overloaded" {
		t.Errorf("the call ended with %v, want UNAVAILABLE", err)
	}
}

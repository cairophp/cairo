package grpcserver

import (
	"context"
	"errors"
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

// dying is an engine whose PHP thread ends with the call it has.
type dying struct{}

func (dying) Dispatch(context.Context, wire.Event) ([]byte, []byte, error) {
	return nil, nil, errors.New("cairo: the PHP thread serving this call stopped")
}

// garbled is an engine whose answer is none.
type garbled struct{}

func (garbled) Dispatch(context.Context, wire.Event) ([]byte, []byte, error) {
	return []byte("?"), nil, nil
}

// What fails inside the server is told in its log, and the client gets
// what an exception that no handler caught gives it.
func TestFailureInsideIsNotTheClientsToRead(t *testing.T) {
	for name, php := range map[string]Dispatcher{"a dead thread": dying{}, "no answer": garbled{}} {
		conn := dial(t, php, false)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := conn.Invoke(ctx, "/helloworld.Greeter/SayHello", &Frame{}, &Frame{}, grpc.ForceCodecV2(NewCodec()))
		if st := status.Convert(err); st.Code() != codes.Internal || st.Message() != "internal error" {
			t.Errorf("%s: the call ended with %v, want INTERNAL and nothing of the server", name, err)
		}
	}
}

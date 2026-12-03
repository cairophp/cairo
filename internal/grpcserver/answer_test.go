package grpcserver

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/cairophp/cairo/internal/wire"
)

// PHP fails a call with whatever number its exception has. Only gRPC's
// error codes go on as they are: any other one is UNKNOWN, so that a number
// which somebody else chose (the status of a server PHP called) is never
// the call's own.
func TestAnswerCode(t *testing.T) {
	for _, c := range []struct {
		meta []byte
		ok   bool
		code codes.Code
	}{
		{[]byte{1, 0, 0, 0, 0}, true, codes.OK},
		{[]byte{0, 5, 0, 0, 0}, false, codes.NotFound},
		{[]byte{0, 16, 0, 0, 0}, false, codes.Unauthenticated},
		{[]byte{0, 0, 0, 0, 0}, false, codes.Unknown},
		{[]byte{0, 17, 0, 0, 0}, false, codes.Unknown},
		{[]byte{0, 0xe8, 3, 0, 0}, false, codes.Unknown},
		{[]byte{0, 0xff, 0xff, 0xff, 0xff}, false, codes.Unknown},
	} {
		ok, code, err := answer(c.meta)
		if err != nil || ok != c.ok || code != c.code {
			t.Errorf("answer(%v) = %v, %v, %v; want %v, %v", c.meta, ok, code, err, c.ok, c.code)
		}
	}
	if _, _, err := answer([]byte{0, 5}); err == nil {
		t.Error("an answer of two bytes was read")
	}
}

// misfit stands for a PHP handler whose reply does not match the proto: one
// it returns, and before that, for a streaming method, one it sends.
type misfit struct {
	sent chan error // how the send of a streaming method ended
}

func (p *misfit) Dispatch(_ context.Context, ev wire.Event) (meta, body []byte, err error) {
	reply := wire.Encode(map[string]any{"password_of_the_day": "hunter2"})
	if e := ev.(*event); e.Stream != 0 {
		_, err := StreamTrySend(e.Stream, reply)
		p.sent <- err
		return []byte{0, byte(codes.Internal), 0, 0, 0}, []byte(status.Convert(err).Message()), nil
	}
	return []byte{1, 0, 0, 0, 0}, reply, nil
}

// What was wrong with a reply of the handler's is in the log. The call's
// status, and the exception PHP gets for a send, name the message's type
// and nothing of what the handler wrote.
func TestMisfitReplyIsForTheLog(t *testing.T) {
	php := &misfit{sent: make(chan error, 1)}
	var log bytes.Buffer
	conn := dialLogging(t, php, false, slog.New(slog.NewTextHandler(&log, nil)))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err := conn.Invoke(ctx, "/helloworld.Greeter/SayHello", &Frame{}, &Frame{}, grpc.ForceCodecV2(NewCodec()))
	if st := status.Convert(err); st.Code() != codes.Internal || st.Message() != "handler returned an invalid helloworld.HelloReply" {
		t.Errorf("a reply that was returned: %v", err)
	}
	err = drain(countUp(t, conn))
	sent := within(t, "the handler's send", php.sent)
	for what, err := range map[string]error{"the send": sent, "the call": err} {
		if st := status.Convert(err); st.Code() != codes.Internal || st.Message() != "invalid helloworld.HelloReply" {
			t.Errorf("a reply that was sent, %s: %v", what, err)
		}
	}
	if n := strings.Count(log.String(), "password_of_the_day"); n != 2 {
		t.Errorf("the log names what was wrong %d times, want 2:\n%s", n, log.String())
	}
}

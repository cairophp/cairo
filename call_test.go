package cairo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/cairophp/cairo"
	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/wire"
)

// php stands in for the server: a handler that returns its arguments, and
// one for each way a call can fail.
func php(ctx context.Context, name string, args []byte) ([]byte, *funcs.Failure) {
	switch name {
	case "echo":
		return args, nil
	case "text":
		res, _ := wire.Marshal("not a point")
		return res, nil
	case "late":
		return nil, &funcs.Failure{Kind: "deadline_exceeded", Message: "the handler's own"}
	case "left":
		return nil, &funcs.Failure{Kind: "canceled"}
	}
	return nil, &funcs.Failure{Kind: name, Message: "said PHP"}
}

func TestCallWithNoServer(t *testing.T) {
	funcs.ServeHandlers(nil)
	var e cairo.Error
	if err := cairo.Call(context.Background(), "echo", nil, nil); !errors.As(err, &e) || e.Kind != "not_running" {
		t.Fatalf("got %v", err)
	}
}

func TestCallCrossesValuesBothWays(t *testing.T) {
	funcs.ServeHandlers(php)
	t.Cleanup(func() { funcs.ServeHandlers(nil) })
	ctx := context.Background()

	var got points
	in := points{From: point{30, 31}, To: point{24, 32}}
	if err := cairo.Call(ctx, "echo", in, &got); err != nil || got != in {
		t.Errorf("a struct: %+v, %v", got, err)
	}
	var empty map[string]any
	if err := cairo.Call(ctx, "echo", nil, &empty); err != nil || len(empty) != 0 {
		t.Errorf("no arguments: %v, %v", empty, err)
	}
	if err := cairo.Call(ctx, "echo", in, nil); err != nil {
		t.Errorf("a result that nobody reads: %v", err)
	}
}

func TestCallFailuresHaveTheirKind(t *testing.T) {
	funcs.ServeHandlers(php)
	t.Cleanup(func() { funcs.ServeHandlers(nil) })
	ctx := context.Background()

	var e cairo.Error
	if err := cairo.Call(ctx, "not_found", nil, nil); !errors.As(err, &e) || e != (cairo.Error{Kind: "not_found", Message: "said PHP"}) {
		t.Errorf("the handler's kind: %v", err)
	}
	var p point
	if err := cairo.Call(ctx, "text", nil, &p); !errors.As(err, &e) || e.Kind != "result" {
		t.Errorf("a result that does not fit: %v", err)
	}
	if err := cairo.Call(ctx, "echo", make(chan int), nil); !errors.As(err, &e) || e.Kind != "arguments" {
		t.Errorf("arguments with no form in PHP: %v", err)
	}
	// A context's end is the context's error, whichever side saw it.
	if err := cairo.Call(ctx, "late", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a deadline that PHP saw: %v", err)
	}
	if err := cairo.Call(ctx, "left", nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancellation that PHP saw: %v", err)
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if err := cairo.Call(ended, "not_found", nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("a context that ended: %v", err)
	}
}

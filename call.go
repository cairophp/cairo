package cairo

import (
	"context"
	"fmt"

	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/wire"
)

// Call runs the PHP handler that the app's server.php declared under name
// and reads what it returned into out:
//
//	$app->handle('orders.paid', function (array $order, Context $ctx): array {
//	    return ['ok' => $orders->markPaid((int) $order['id'])];
//	});
//
//	var res struct{ OK bool `json:"ok"` }
//	err := cairo.Call(ctx, "orders.paid", Order{ID: 7}, &res)
//
// in is what the handler gets as its array, written as a function's result
// is (a struct or a map; nil is an empty array), and out a pointer that the
// handler's result is read into as a function's argument is, or nil for a
// result that nobody reads. Nothing of PHP's memory is shared: both are
// copies.
//
// The handler runs as a request does: in a fiber of a PHP thread, under a
// context of its own that ends with ctx, so give ctx the time a call may
// take. Call waits for the answer; a call counts against maxInFlight() as a
// request does. When ctx ends first, Call returns its error and PHP ends
// the handler; a handler that a deadline of its own ended (an uncaught
// Cairo\Context\DeadlineExceeded) returns context.DeadlineExceeded as
// well. Every other failure is an Error: the handler's own kind
// when it threw a Cairo\NativeException, "php" with the message for any
// other exception (the log has the trace), "unknown_handler" for a name
// that server.php did not declare, "result" when what the handler returned
// does not fit out, "not_running" where no server runs (a test, cairo php),
// and "reentrant" for a call that would wait for itself: from a QuickFunc,
// which holds its PHP thread, and from inside a Func (a call with the
// Func's ctx) where a thread serves one request at a time or the app set
// maxInFlight(), because the request that waits for the Func holds the
// place the handler would need.
func Call(ctx context.Context, name string, in, out any) error {
	if in == nil {
		in = struct{}{}
	}
	args, err := wire.Marshal(in)
	if err != nil {
		return Error{Kind: funcs.Arguments, Message: err.Error()}
	}
	res, failed := funcs.CallHandler(ctx, name, args)
	if failed != nil {
		return callFailed(ctx, failed)
	}
	if out == nil {
		return nil
	}
	if err := unmarshalResult(res, out); err != nil {
		return Error{Kind: "result", Message: err.Error()}
	}
	return nil
}

// unmarshalResult reads the handler's result into out. A panic of the
// decoder's is an error of the call: Call runs on a goroutine of the app's,
// where nothing of Cairo's would recover it.
func unmarshalResult(res []byte, out any) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("wire: %v", v)
		}
	}()
	return wire.Unmarshal(res, out)
}

// callFailed is a failed call's error. A call that its context ended
// returns the context's error, whichever side saw the end first: PHP ends
// the handler at the deadline it was given, and its answer can be here
// before ctx itself says so.
func callFailed(ctx context.Context, failed *funcs.Failure) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case failed.Kind == "deadline_exceeded":
		return context.DeadlineExceeded
	case failed.Kind == "canceled":
		return context.Canceled
	}
	return Error{Kind: failed.Kind, Message: failed.Message}
}

// OnStart registers a function that runs once the server has started: a
// consumer of a queue, a timer, whatever of the app lives beside its
// requests and calls PHP with Call. It runs on a goroutine of its own, and
// ctx ends when the server stops: return then. An error it returns before
// that is logged. Call it from init(). cairo php starts no server and runs
// none of them.
func OnStart(fn func(ctx context.Context) error) {
	funcs.OnStart(fn)
}

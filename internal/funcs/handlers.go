package funcs

import (
	"context"
	"sync/atomic"
)

// The other direction: what code of an app asks of the server it is built
// into, once that runs. It is a call on bytes too (a handler's name and its
// arguments in wire's form in, its result out), so the side of another
// language has the same to write as for a function.

// The kinds of a handler call's failure that Cairo names itself. A handler
// names its own by throwing a Cairo\NativeException.
const (
	// UnknownHandler: server.php declared no handler of that name.
	UnknownHandler = "unknown_handler"
	// Reentrant: the call came from where no PHP thread is sure to be free
	// to answer it, and would wait for itself.
	Reentrant = "reentrant"
	// NotRunning: no server runs in this process (a test of the app's Go
	// code, `cairo php`), or it has not started yet.
	NotRunning = "not_running"
	// Threw: the handler threw; the message is the exception's.
	Threw = "php"
)

// HandlerCall runs the handler that server.php declared under name with
// args, as wire.Marshal writes them, and returns its result in wire's form.
type HandlerCall func(ctx context.Context, name string, args []byte) ([]byte, *Failure)

var handlers atomic.Pointer[HandlerCall]

// ServeHandlers says how handlers are called from now on: the server's
// adapter, once the PHP threads run. nil is nobody.
func ServeHandlers(call HandlerCall) { handlers.Store(&call) }

// CallHandler calls a handler of the server this process runs.
func CallHandler(ctx context.Context, name string, args []byte) ([]byte, *Failure) {
	call := handlers.Load()
	if call == nil || *call == nil {
		return nil, &Failure{Kind: NotRunning, Message: "no server runs in this process that could call the handler " + name}
	}
	return (*call)(ctx, name, args)
}

var starts []func(context.Context) error

// OnStart adds a function that the server runs once it has started, on a
// goroutine of its own, under a context that ends when the server stops.
// It is for init(), as Register is.
func OnStart(fn func(context.Context) error) {
	if sealed.Load() {
		panic("cairo: OnStart called after the start: call it from init()")
	}
	starts = append(starts, fn)
}

// Starts returns what OnStart was given.
func Starts() []func(context.Context) error { return starts }

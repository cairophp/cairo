package sapi

import (
	"context"
	"fmt"
	"runtime/debug"
	"strings"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/wire"
)

// Handlers: the PHP of an app that its Go code calls by name (cairo.Call).
// server.php declares them ($app->handle()), and a call is a request to
// the engine, as a server's is: an event for Engine.Dispatch, which the
// least busy PHP thread answers in a fiber (php/handler_answer.php), under
// the caller's context. Go code reaches the handlers that were declared and
// nothing else of PHP.
func init() {
	registerPHP("handler_answer.php")
	core.RegisterStart(startHandlers)
}

// inFunc marks the context a native function that waits is given: a call
// of a handler with it comes from inside a request that waits for it.
type inFunc struct{}

type handlers struct {
	engine *core.Engine
	ids    map[string]int // name => handler id, as server.php declared them
	// held: a request holds what a handler would need while it waits for a
	// native function, its thread (isolated and classic mode) or one of
	// the places of maxInFlight(). A call from inside the function would
	// wait for the request that waits for it.
	held bool
}

// startHandlers reads the handlers' names from the declaration, lets the
// app's Go code call them, and starts what it registered with OnStart
// under a context that ends when the engine stops.
func startHandlers(e *core.Engine) error {
	h := &handlers{engine: e, ids: map[string]int{}}
	spec := e.Spec()
	if err := spec.Section("handlers", &h.ids); err != nil {
		return err
	}
	for name := range h.ids {
		if !funcs.ValidName(name) {
			return fmt.Errorf("handle(): %q is not a handler's name", name)
		}
	}
	h.held = spec.Isolated || spec.Classic || spec.MaxInFlight > 0
	funcs.ServeHandlers(h.call)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-e.Stopping()
		cancel()
	}()
	for _, fn := range funcs.Starts() {
		go runStart(ctx, fn)
	}
	return nil
}

// runStart runs one function of OnStart, or of a Rust library's `start`, to its end. Its failure is the app's
// and not the server's: it is logged, a panic too, and the server goes on.
func runStart(ctx context.Context, fn func(context.Context) error) {
	defer func() {
		if r := recover(); r != nil {
			core.Logger().Error("a function that the server started panicked", "panic", r, "stack", string(debug.Stack()))
		}
	}()
	if err := fn(ctx); err != nil && ctx.Err() == nil {
		core.Logger().Error("a function that the server started failed", "err", err)
	}
}

// call is funcs.HandlerCall: one handler call, from its name and arguments
// to its result.
func (h *handlers) call(ctx context.Context, name string, args []byte) ([]byte, *funcs.Failure) {
	id, ok := h.ids[name]
	switch {
	case !ok:
		return nil, &funcs.Failure{Kind: funcs.UnknownHandler, Message: "server.php declares no handler named " + name}
	case core.OnPHPThread():
		return nil, &funcs.Failure{Kind: funcs.Reentrant, Message: "the PHP thread that made this call waits for it (a QuickFunc, or a Func called outside a request's fiber) and may be the one to answer the handler " + name}
	case h.held && ctx.Value(inFunc{}) != nil:
		return nil, &funcs.Failure{Kind: funcs.Reentrant, Message: "the request that waits for this function holds the place the handler " + name + " would run in (isolated or classic mode, or maxInFlight())"}
	}
	select {
	case <-h.engine.Stopping():
		// The PHP threads end with what they hold, and take nothing new.
		return nil, &funcs.Failure{Kind: funcs.NotRunning, Message: "the server is stopping, and the handler " + name + " was not called"}
	default:
	}
	meta, body, err := h.engine.Dispatch(ctx, &handlerEvent{name: name, id: id, args: args})
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, &funcs.Failure{Kind: core.CtxError(ctx), Message: ctx.Err().Error()}
	case err != nil:
		// The PHP thread ended with the call (a fatal error), or the engine has stopped.
		return nil, &funcs.Failure{Kind: funcs.Internal, Message: err.Error()}
	case len(meta) > 0 && meta[0] == 1:
		return body, nil
	}
	kind, message, _ := strings.Cut(string(body), "\x00")
	return nil, &funcs.Failure{Kind: kind, Message: message}
}

// handlerEvent is a handler call as PHP receives it.
type handlerEvent struct {
	name string
	id   int
	args []byte // in wire's form
}

// RouteName is how the slow request log names the call.
func (ev *handlerEvent) RouteName() string { return "handler:" + ev.name }

func (ev *handlerEvent) AppendWire(b []byte, id int64, deadline float64) []byte {
	n := 4
	if deadline > 0 {
		n++
	}
	b = wire.AppendMap(b, n)
	b = wire.AppendString(wire.AppendKey(b, "type"), "handler")
	b = wire.AppendInt(wire.AppendKey(b, "id"), id)
	if deadline > 0 {
		b = wire.AppendFloat(wire.AppendKey(b, "deadline"), deadline)
	}
	b = wire.AppendInt(wire.AppendKey(b, "handler"), int64(ev.id))
	b = wire.AppendKey(b, "args")
	if len(ev.args) == 0 {
		return wire.AppendNull(b)
	}
	return append(b, ev.args...)
}

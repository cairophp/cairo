package sapi

import (
	"context"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/wire"
)

// Native functions: what an app compiled into the binary for its PHP code
// to call with Cairo\Native::call() (internal/funcs has them, whatever
// language's side registered them).

func init() {
	registerPHP("native.php", `Cairo\Native`, `Cairo\NativeException`)
}

// nativeOp is the prefix of the operation that a native function which
// waits runs as, and of the name a quick one has in the log. A function's
// name has no colon, so no function can take the name of another
// operation, and Cairo\Native asks for a name of its tables only.
const nativeOp = "fn:"

// RegisterFuncs gives each registered native function its way from PHP. A
// function that waits is an operation, one of its own and not one that all
// share, so that the slow log and a panic name the function, and a call
// pays for no envelope (303 to 345 ns for a shared operation with the name
// among its arguments against 155 to 198). A quick one is called from C by
// its number (native_quick.go). Call it from an init() of package main,
// which Go runs after that of every package that registers functions.
func RegisterFuncs() {
	waits := map[string]string{}
	for _, f := range funcs.All() {
		if f.Quick {
			direct = append(direct, directFn{f, len(quick)})
			quick = append(quick, f)
			continue
		}
		direct = append(direct, directFn{f, -1})
		op := nativeOp + f.Name
		core.RegisterOp(op, func(ctx context.Context, args []byte) (any, error) {
			// A handler call from inside the function is told by its context (handlers.go).
			res, failed := f.Call(context.WithValue(ctx, inFunc{}, true), args, nil)
			if failed != nil {
				return nil, (*nativeFailure)(failed)
			}
			return wire.Raw(res), nil
		})
		waits[f.Name] = op
	}
	// What a PHP thread asks for once: the functions that a fiber waits
	// for, each with its operation.
	table := wire.Raw(wire.Encode(waits))
	core.RegisterOp("native.funcs", func(context.Context, []byte) (any, error) { return table, nil })
}

// nativeFailure is a function's failure as an operation's error, which the
// engine hands to PHP as a text: a zero byte, the kind, a zero byte, the
// message. No error of the engine's own begins with a zero byte, so
// Cairo\Native knows the two apart, and a call that worked carries nothing
// for it.
type nativeFailure funcs.Failure

func (f *nativeFailure) Error() string { return "\x00" + f.Kind + "\x00" + f.Message }

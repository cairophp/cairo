// Package cairo is what Go code writes against to be called from the PHP of
// an app that Cairo serves: functions compiled into the binary, which PHP
// calls by name with Cairo\Native::call().
//
//	func init() {
//		cairo.QuickFunc("geo.distance", func(in Points) (float64, error) { ... })
//		cairo.Func("geo.geocode", func(ctx context.Context, in Query) (Place, error) { ... })
//	}
//
//	$km = Cairo\Native::call('geo.distance', ['from' => $a, 'to' => $b]);
//
// A function takes one value and returns one. The array PHP passes is read
// into the argument's type as encoding/json reads an object, by its `json`
// tags, and the result is written back the same way (a struct or a map is
// an array with string keys, a slice a list, a []byte a binary string). No
// JSON text is made on the way.
//
// What a function returns as its error is thrown in PHP as a
// Cairo\NativeException, whose kind is "error", or the Kind of an Error.
// The text of an error reaches the PHP code that called, so it is the
// function's to keep what a client must not read out of it.
package cairo

import (
	"context"
	"errors"
	"reflect"

	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/wire"
)

// Error is a failure that PHP code tells apart by its kind:
//
//	return Place{}, cairo.Error{Kind: "not_found", Message: "no such place"}
//
//	try {
//	    $place = Native::call('geo.geocode', ['q' => $q]);
//	} catch (NativeException $e) {
//	    if ($e->kind === 'not_found') { ... }
//	}
//
// Cairo's own kinds are "unknown" (no function has the name), "arguments"
// (what PHP passed does not fit the argument's type), "error" (an error
// that names no kind) and "internal" (the function panicked, or its result
// has no form in PHP).
type Error struct {
	Kind    string
	Message string
}

func (e Error) Error() string { return e.Message }

// Func registers fn under name for PHP to call. It is for a function that
// may wait (a query, a call to a service, a long computation): it runs on a
// goroutine while the fiber that called it is suspended and its PHP thread
// serves other requests. ctx is the calling request's: it ends at the
// request's deadline, when its client leaves, or when the PHP context that
// called is canceled, and the call then ends in PHP with that context's
// exception whatever fn returns. Pass it to everything that waits: the
// request's client has its answer at the deadline in any case and the
// thread serves on, but a function that goes on past the end of ctx keeps
// its goroutine, and the fiber that called it, until it returns.
//
// Call it from init(). A name is lowercase words of letters, digits and
// underscores joined by dots ("geo.distance"), 64 bytes at most; one that is
// malformed or registered twice panics, as http.Handle does.
func Func[In, Out any](name string, fn func(context.Context, In) (Out, error)) {
	register[In, Out](name, false, func(ctx context.Context, args, out []byte) ([]byte, *funcs.Failure) {
		var in In
		if err := wire.Unmarshal(args, &in); err != nil {
			return nil, &funcs.Failure{Kind: funcs.Arguments, Message: err.Error()}
		}
		res, err := fn(ctx, in)
		return answer(out, res, err)
	})
}

// QuickFunc registers a function that never waits: it computes, or reads
// what the process has in memory. It runs on the PHP thread that calls it,
// for a few hundred nanoseconds around its own time, and that thread runs
// nothing else meanwhile, which is why it has no context: there is nothing
// to wait for that a context could end. A function that locks, reads a
// file or talks to anything belongs to Func.
func QuickFunc[In, Out any](name string, fn func(In) (Out, error)) {
	register[In, Out](name, true, func(_ context.Context, args, out []byte) ([]byte, *funcs.Failure) {
		var in In
		if err := wire.Unmarshal(args, &in); err != nil {
			return nil, &funcs.Failure{Kind: funcs.Arguments, Message: err.Error()}
		}
		res, err := fn(in)
		return answer(out, res, err)
	})
}

func register[In, Out any](name string, quick bool, call funcs.Call) {
	in := reflect.TypeFor[In]()
	if !takesArray(in) {
		panic("cairo: function " + name + " takes a " + in.String() + ": PHP passes an array, which fills a struct, a map or a slice")
	}
	funcs.Register(funcs.Func{Name: name, Quick: quick, In: in.String(), Out: reflect.TypeFor[Out]().String(), Call: call})
}

// takesArray is whether the array that PHP passes can fill a t.
func takesArray(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct, reflect.Map, reflect.Slice, reflect.Array, reflect.Interface:
		return true
	}
	return false
}

// answer is what a call ends with: the result in wire's form behind b, or
// the failure that PHP throws.
func answer[Out any](b []byte, out Out, err error) ([]byte, *funcs.Failure) {
	if err != nil {
		return nil, failure(err)
	}
	b, err = wire.AppendMarshal(b, out)
	if err != nil {
		return nil, &funcs.Failure{Kind: funcs.Internal, Message: err.Error()}
	}
	return b, nil
}

func failure(err error) *funcs.Failure {
	var e Error
	if p := (*Error)(nil); errors.As(err, &p) && p != nil {
		e = *p
	} else if !errors.As(err, &e) {
		return &funcs.Failure{Kind: funcs.Failed, Message: err.Error()}
	}
	if e.Kind == "" {
		e.Kind = funcs.Failed
	}
	return &funcs.Failure{Kind: e.Kind, Message: e.Message}
}

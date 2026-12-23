package cairo

import (
	"sync"

	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/wire"
)

// codec is what the calls of one function share: the decoder of its
// argument and the encoder of its result, found when it is registered, and
// the memory the two values are in during a call. A struct of four floats
// read and written back measured 155 ns and two allocations with the
// tables asked and the values allocated for each call, and 94 ns and none
// this way (BenchmarkTyped in internal/wire).
type codec[In, Out any] struct {
	in     wire.Decoder[In]
	out    wire.Encoder[Out]
	frames sync.Pool // of *frame[In, Out]
}

type frame[In, Out any] struct {
	in  In
	out Out
}

func newCodec[In, Out any]() *codec[In, Out] {
	c := &codec[In, Out]{in: wire.DecoderOf[In](), out: wire.EncoderOf[Out]()}
	c.frames.New = func() any { return new(frame[In, Out]) }
	return c
}

// call reads args into an In, runs fn with it and appends the result to
// out in wire's form, or says what PHP throws. A frame goes back empty:
// the next call, which may be another request's, starts with zero values
// and finds nothing of this one. One that fn panicked with is dropped.
func (c *codec[In, Out]) call(args, out []byte, fn func(In) (Out, error)) ([]byte, *funcs.Failure) {
	f := c.frames.Get().(*frame[In, Out])
	b, failed := c.run(f, args, out, fn)
	*f = frame[In, Out]{}
	c.frames.Put(f)
	return b, failed
}

func (c *codec[In, Out]) run(f *frame[In, Out], args, out []byte, fn func(In) (Out, error)) ([]byte, *funcs.Failure) {
	if err := c.in.Unmarshal(args, &f.in); err != nil {
		return nil, &funcs.Failure{Kind: funcs.Arguments, Message: err.Error()}
	}
	var err error
	if f.out, err = fn(f.in); err != nil {
		return nil, failure(err)
	}
	b, err := c.out.Append(out, &f.out)
	if err != nil {
		return nil, &funcs.Failure{Kind: funcs.Internal, Message: err.Error()}
	}
	return b, nil
}

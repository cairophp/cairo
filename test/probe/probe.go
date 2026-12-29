// Package probe is the native functions of the end-to-end tests
// (test/native_test.go), which the binary they build has
// (cmd/cairo/examplefuncs.go). Each is there twice: under its name as a
// quick function, which runs on the PHP thread, and with "_later" behind it
// as one that a fiber waits for.
package probe

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/cairophp/cairo"
	"github.com/cairophp/cairo/internal/funcs"
)

func init() {
	both("probe.echo", func(_ context.Context, in any) (any, error) { return in, nil })
	both("probe.typed", typed)
	both("probe.wrap", func(_ context.Context, in Wrapped) (Wrapped, error) { return in, nil })
	both("probe.fail", fail)
	both("probe.big", func(_ context.Context, in struct {
		Bytes int `json:"bytes"`
	}) (string, error) {
		return strings.Repeat("x", min(in.Bytes, 256<<20)), nil
	})
	cairo.Func("probe.wait", wait)
	cairo.Func("probe.stubborn", func(_ context.Context, in struct {
		Ms int `json:"ms"`
	}) (string, error) {
		time.Sleep(time.Duration(in.Ms) * time.Millisecond) // whatever becomes of its context
		return "slept on", nil
	})
	for name, quick := range map[string]bool{"probe.raw": true, "probe.raw_later": false} {
		funcs.Register(funcs.Func{Name: name, Quick: quick, In: "hex", Out: "bytes", Call: raw})
		// The same answers from a function that said its result is a
		// float, or a list that may be null: what a function in another
		// language could get wrong.
		for word, kind := range map[string]funcs.Kind{"float": funcs.Float, "list": funcs.Array} {
			liar, _ := strings.CutSuffix(name, "_later")
			liar = strings.Replace(liar, "raw", "raw_"+word, 1) + strings.TrimPrefix(name, "probe.raw")
			funcs.Register(funcs.Func{Name: liar, Quick: quick, In: "hex", Out: word, Call: raw,
				Params: []funcs.Param{{Name: "hex", Kind: funcs.String}}, Result: kind, ResultNull: kind == funcs.Array})
		}
	}
}

func both[In, Out any](name string, fn func(context.Context, In) (Out, error)) {
	cairo.QuickFunc(name, func(in In) (Out, error) { return fn(context.Background(), in) })
	cairo.Func(name+"_later", fn)
}

// Order is an argument with a field of each kind that PHP has a value for.
type Order struct {
	ID     int64             `json:"id"`
	Total  float64           `json:"total"`
	Paid   bool              `json:"paid"`
	Note   string            `json:"note"`
	Blob   []byte            `json:"blob"`
	Tags   []string          `json:"tags"`
	Labels map[string]string `json:"labels"`
	Lines  []Line            `json:"lines"`
	Coupon *string           `json:"coupon"`
	Secret string            `json:"-"`
	Extra  string            `json:"extra,omitempty"`
}

// Wrapped has a field that takes any value.
type Wrapped struct {
	Value any `json:"value"`
}

// Line is a struct inside a list.
type Line struct {
	SKU string `json:"sku"`
	Qty int    `json:"qty"`
}

// typed reads the array into a struct and writes the struct back.
func typed(_ context.Context, in Order) (Order, error) {
	in.Secret = "never written"
	return in, nil
}

func fail(_ context.Context, in struct {
	How string `json:"how"`
}) (string, error) {
	switch in.How {
	case "kind":
		return "", cairo.Error{Kind: "not_found", Message: "no such order"}
	case "plain":
		return "", errors.New("the database said no")
	case "long":
		return "", errors.New(strings.Repeat("e", 20_000))
	case "panic":
		panic("a bug in a native function")
	}
	return "fine", nil
}

// wait is a function that waits: for ms milliseconds, or until the
// context of its call ends.
func wait(ctx context.Context, in struct {
	Ms int `json:"ms"`
}) (string, error) {
	select {
	case <-time.After(time.Duration(in.Ms) * time.Millisecond):
		return "waited", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// raw answers with the bytes that its argument spells in hexadecimal, as
// they are: how the tests show the decoder in C the values of
// internal/wire/testdata/vectors.txt, the malformed ones too. Only code of
// this module can register a call on bytes.
func raw(_ context.Context, args, out []byte) ([]byte, *funcs.Failure) {
	// The argument is ['hex' => '...']: a map of one string.
	const head = 1 + 4 + 4 + len("hex") + 1 + 4
	if len(args) < head {
		return nil, &funcs.Failure{Kind: funcs.Arguments, Message: "probe.raw takes ['hex' => string]"}
	}
	b, err := hex.AppendDecode(out, args[head:])
	if err != nil {
		return nil, &funcs.Failure{Kind: funcs.Arguments, Message: err.Error()}
	}
	return b, nil
}

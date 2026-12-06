package cairo_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cairophp/cairo"
	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/wire"
)

type point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

type points struct {
	From point `json:"from"`
	To   point `json:"to"`
}

type ctxKey struct{}

// Registration ends with the first look at the table, so every function of
// these tests is registered here.
func init() {
	cairo.QuickFunc("test.sum", func(in points) (float64, error) {
		return in.From.Lat + in.From.Lng + in.To.Lat + in.To.Lng, nil
	})
	cairo.Func("test.ctx", func(ctx context.Context, _ struct{}) (map[string]any, error) {
		return map[string]any{"value": ctx.Value(ctxKey{})}, nil
	})
	cairo.QuickFunc("test.fail", func(in struct {
		How string `json:"how"`
	}) (*point, error) {
		switch in.How {
		case "kind":
			return nil, cairo.Error{Kind: "not_found", Message: "no such place"}
		case "pointer":
			return nil, &cairo.Error{Kind: "busy", Message: "try later"}
		case "wrapped":
			return nil, fmt.Errorf("lookup: %w", cairo.Error{Kind: "busy", Message: "try later"})
		case "no kind":
			return nil, cairo.Error{Message: "nameless"}
		case "plain":
			return nil, errors.New("plain failure")
		}
		return nil, nil
	})
	cairo.QuickFunc("test.channel", func(struct{}) (chan int, error) { return make(chan int), nil })
	cairo.QuickFunc("test.list", func(in []string) (int, error) { return len(in), nil })
	cairo.QuickFunc("test.any", func(in any) (any, error) { return in, nil })
}

func call(t *testing.T, name string, ctx context.Context, args any) ([]byte, *funcs.Failure) {
	t.Helper()
	for _, f := range funcs.All() {
		if f.Name == name {
			return f.Call(ctx, wire.Encode(args), nil)
		}
	}
	t.Fatalf("no function %s", name)
	return nil, nil
}

func TestQuickFuncReadsAndWrites(t *testing.T) {
	res, failed := call(t, "test.sum", context.Background(), map[string]any{
		"from": map[string]any{"lat": 1.5, "lng": 2}, "to": map[string]any{"lat": 3, "lng": 4}, "more": true,
	})
	if failed != nil {
		t.Fatal(failed)
	}
	var sum float64
	if err := wire.Unmarshal(res, &sum); err != nil || sum != 10.5 {
		t.Fatalf("sum %v, %v", sum, err)
	}
}

func TestFuncGetsTheCallsContext(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxKey{}, "the request's")
	res, failed := call(t, "test.ctx", ctx, []any{}) // PHP's empty array
	if failed != nil {
		t.Fatal(failed)
	}
	var out map[string]any
	if err := wire.Unmarshal(res, &out); err != nil || out["value"] != "the request's" {
		t.Fatalf("%v, %v", out, err)
	}
}

func TestFailuresHaveTheirKind(t *testing.T) {
	for how, want := range map[string]funcs.Failure{
		"kind":    {Kind: "not_found", Message: "no such place"},
		"pointer": {Kind: "busy", Message: "try later"},
		"wrapped": {Kind: "busy", Message: "try later"},
		"no kind": {Kind: funcs.Failed, Message: "nameless"},
		"plain":   {Kind: funcs.Failed, Message: "plain failure"},
	} {
		_, failed := call(t, "test.fail", context.Background(), map[string]any{"how": how})
		if failed == nil || *failed != want {
			t.Errorf("%s: %+v, want %+v", how, failed, want)
		}
	}
	res, failed := call(t, "test.fail", context.Background(), map[string]any{"how": "none"})
	if failed != nil || string(res) != string(wire.Encode(nil)) {
		t.Errorf("a nil pointer: %x, %+v", res, failed)
	}
}

func TestArgumentsThatDoNotFit(t *testing.T) {
	for name, args := range map[string]any{
		"a string for a struct": map[string]any{"from": "here"},
		"a string for a number": map[string]any{"from": map[string]any{"lat": "north"}},
	} {
		_, failed := call(t, "test.sum", context.Background(), args)
		if failed == nil || failed.Kind != funcs.Arguments {
			t.Errorf("%s: %+v", name, failed)
		}
	}
	for _, f := range funcs.All() {
		if _, failed := f.Call(context.Background(), []byte{wire.TagMap, 9}, nil); failed == nil || failed.Kind != funcs.Arguments {
			t.Errorf("%s took malformed arguments: %+v", f.Name, failed)
		}
	}
}

func TestResultWithNoFormInPHP(t *testing.T) {
	_, failed := call(t, "test.channel", context.Background(), []any{})
	if failed == nil || failed.Kind != funcs.Internal {
		t.Fatalf("%+v", failed)
	}
}

func TestListsAndUntypedValues(t *testing.T) {
	res, failed := call(t, "test.list", context.Background(), []any{"a", "b"})
	if failed != nil || string(res) != string(wire.Encode(2)) {
		t.Errorf("list: %x, %+v", res, failed)
	}
	in := map[string]any{"n": int64(7), "s": "x", "l": []any{1.5, nil}}
	res, failed = call(t, "test.any", context.Background(), in)
	if failed != nil || string(res) != string(wire.Encode(in)) {
		t.Errorf("any: %x, %+v", res, failed)
	}
}

func TestTheTableNamesTypes(t *testing.T) {
	for _, f := range funcs.All() {
		if f.Name == "test.sum" {
			if !f.Quick || f.In != "cairo_test.points" || f.Out != "float64" {
				t.Errorf("%+v", f)
			}
			return
		}
	}
	t.Fatal("test.sum is not registered")
}

func TestRegistrationRefuses(t *testing.T) {
	funcs.All() // registration has ended
	for name, register := range map[string]func(){
		"takes a string":    func() { cairo.QuickFunc("test.scalar", func(string) (int, error) { return 0, nil }) },
		"after the start":   func() { cairo.QuickFunc("test.late", func(struct{}) (int, error) { return 0, nil }) },
		"a malformed name":  func() { cairo.QuickFunc("Test.Name", func(struct{}) (int, error) { return 0, nil }) },
		"a name of an op's": func() { cairo.QuickFunc("fn:test", func(struct{}) (int, error) { return 0, nil }) },
	} {
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Errorf("%s: registered", name)
				} else if !strings.HasPrefix(fmt.Sprint(r), "cairo: ") {
					t.Errorf("%s: %v", name, r)
				}
			}()
			register()
		}()
	}
}

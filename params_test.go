package cairo_test

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cairophp/cairo"
	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/wire"
)

// search has a parameter of each kind, and three at its end that a call
// may leave out.
type search struct {
	Query  string            `json:"query"`
	Limit  int               `json:"limit"`
	Near   point             `json:"near"`
	Radius float32           `json:"radius"`
	Exact  bool              `json:"exact"`
	Tags   []string          `json:"tags"`
	Key    []byte            `json:"key"`
	Meta   map[string]any    `json:"meta"`
	Raw    json.RawMessage   `json:"raw"`
	Any    any               `json:"any"`
	Places []point           `json:"places"`
	Deep   map[string]parcel `json:"deep"`
	Skip   string            `json:"-"`
	After  *int64            `json:"after"`
	Page   int               `json:"page,omitempty"`
	Sort   *string           `json:"sort"`
}

// numbers is as many numbers as cross with nothing packed.
type numbers struct {
	A int64   `json:"a"`
	B int     `json:"b"`
	X float64 `json:"x"`
	Y float64 `json:"y"`
	P bool    `json:"p"`
	Q bool    `json:"q"`
	C int64   `json:"c"`
	Z float64 `json:"z,omitempty"`
}

func init() {
	cairo.QuickFunc("params.search", func(search) ([]point, error) { return nil, nil })
	cairo.QuickFunc("params.numbers", func(in numbers) (float64, error) {
		if in.A == -1 {
			panic("on purpose")
		}
		if in.A == -2 {
			return 0, cairo.Error{Kind: "negative", Message: "minus two"}
		}
		sum := float64(in.A) + float64(in.B) + in.X + in.Y + float64(in.C) + in.Z
		if in.P != in.Q {
			sum = -sum
		}
		return sum, nil
	})
	cairo.QuickFunc("params.int", func(in struct {
		N int64 `json:"n"`
	}) (int64, error) {
		return in.N, nil
	})
	cairo.QuickFunc("params.bool", func(in struct {
		N float64 `json:"n"`
	}) (bool, error) {
		return math.IsNaN(in.N), nil
	})
	cairo.Func("params.waits", func(_ context.Context, in numbers) (float64, error) { return 0, nil })
	// Each of these takes the one array, or is packed.
	cairo.QuickFunc("params.narrow", func(struct {
		N int32 `json:"n"`
	}) (int64, error) {
		return 0, nil
	})
	cairo.QuickFunc("params.text", func(numbers) (string, error) { return "", nil })
	cairo.QuickFunc("params.nine", func(struct{ A, B, C, D, E, F, G, H, I float64 }) (float64, error) { return 0, nil })
	cairo.QuickFunc("params.dashed", func(struct {
		N int `json:"per-page"`
	}) (int, error) {
		return 0, nil
	})
	cairo.QuickFunc("params.this", func(struct {
		This int `json:"this"`
	}) (int, error) {
		return 0, nil
	})
	cairo.QuickFunc("params.none", func(struct{}) (*point, error) { return nil, nil })
	cairo.QuickFunc("params.when", func(struct {
		At time.Time `json:"at"`
	}) (time.Time, error) {
		return time.Time{}, nil
	})
	cairo.QuickFunc("params.count", func(struct {
		N uint64 `json:"n"`
	}) (uint64, error) {
		return 0, nil
	})
	cairo.QuickFunc("params.index", func(struct{}) (map[string][]byte, error) { return nil, nil })
	cairo.QuickFunc("params.embedded", func(struct {
		*point
		N float64 `json:"n"`
	}) (float64, error) {
		return 0, nil
	})
}

func function(t *testing.T, name string) funcs.Func {
	t.Helper()
	for _, f := range funcs.All() {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("no function %s", name)
	return funcs.Func{}
}

// signature is f's own PHP function as its stub would have it.
func signature(f funcs.Func) string {
	if f.Params == nil {
		return "(array $args): " + f.ResultDoc
	}
	params := make([]string, len(f.Params))
	for i, p := range f.Params {
		params[i] = p.Doc + " $" + p.Name
		if p.Null {
			params[i] = "?" + params[i]
		}
		if p.Optional {
			params[i] += " = null"
		}
	}
	return "(" + strings.Join(params, ", ") + "): " + f.ResultDoc
}

func TestParametersAreTheFieldsOfTheArgument(t *testing.T) {
	for name, want := range map[string]string{
		"test.sum": "(array{lat: float, lng: float} $from, array{lat: float, lng: float} $to): float",
		"params.search": "(string $query, int $limit, array{lat: float, lng: float} $near, float $radius, bool $exact, " +
			"?list<string> $tags, ?string $key, ?array<string, mixed> $meta, ?mixed $raw, ?mixed $any, " +
			"?list<array{lat: float, lng: float}> $places, " +
			"?array<string, array{note: string, n: int, to?: array{lat: float, lng: float}|null, tags: list<string>, meta: array<string, string>, extra: mixed}> $deep, " +
			"?int|null $after = null, int $page = null, ?string|null $sort = null): list<array{lat: float, lng: float}>",
		"params.numbers":  "(int $a, int $b, float $x, float $y, bool $p, bool $q, int $c, float $z = null): float",
		"params.waits":    "(int $a, int $b, float $x, float $y, bool $p, bool $q, int $c, float $z = null): float",
		"params.dashed":   "(array $args): int",
		"params.this":     "(array $args): int",
		"params.none":     "(): array{lat: float, lng: float}|null",
		"params.when":     "(array<string, mixed> $at): mixed", // a time is written by its own method
		"params.count":    "(int $n): int|float",
		"params.index":    "(): array<string, string>",
		"test.list":       "(array $args): int",
		"test.any":        "(array $args): mixed",
		"params.embedded": "(float $lat, float $lng, float $n): float",
	} {
		if got := signature(function(t, name)); got != want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
	if f := function(t, "params.none"); f.Params == nil || len(f.Params) != 0 || !f.ResultNull || f.Result != funcs.Array {
		t.Errorf("a function of no fields: %+v", f)
	}
	// What PHP is told of a result holds for every value Go writes.
	for name, want := range map[string]funcs.Kind{"params.when": funcs.Mixed, "params.count": funcs.Mixed, "params.index": funcs.Array, "params.search": funcs.Array} {
		if f := function(t, name); f.Result != want || f.Result == funcs.Array && f.ResultNull {
			t.Errorf("the result of %s: kind %d, null %v", name, f.Result, f.ResultNull)
		}
	}
}

// Only a quick function whose parameters and result all cross as eight
// bytes that need no check is called that way.
func TestWhichFunctionsAreCalledWithNumbersAlone(t *testing.T) {
	for name, want := range map[string]bool{
		"params.numbers": true, "params.int": true, "params.bool": true,
		"params.waits":    false, // it waits
		"params.narrow":   false, // an int32 has values PHP's int is too large for
		"params.text":     false, // its result is no number
		"params.nine":     false, // more than eight
		"params.dashed":   false, // it takes the array
		"params.embedded": false, // a field behind a pointer
		"test.sum":        false,
	} {
		if got := function(t, name).Scalars != nil; got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

func bits(f float64) uint64 { return math.Float64bits(f) }

// A call with numbers alone answers as the call on bytes does.
func TestNumbersAloneAnswerAsTheCallOnBytes(t *testing.T) {
	f := function(t, "params.numbers")
	for _, in := range []numbers{
		{},
		{A: 1, B: 2, X: 0.5, Y: 0.25, P: true, Q: true, C: 3, Z: 0.125},
		{A: math.MinInt64, B: math.MaxInt64, X: math.Inf(1), P: true},
		{X: math.NaN()},
		{A: -2},
		{A: -1},
		{A: 5}, // after a panic and a failure: nothing of them is left
	} {
		slots := []uint64{uint64(in.A), uint64(in.B), bits(in.X), bits(in.Y), 0, 0, uint64(in.C), bits(in.Z)}
		if in.P {
			slots[4] = 1
		}
		if in.Q {
			slots[5] = 7 // any value that is not zero
		}
		got, gotFailed := scalars(f, slots)
		args, err := wire.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		res, wantFailed := packed(f, args)
		if (gotFailed == nil) != (wantFailed == nil) || gotFailed != nil && *gotFailed != *wantFailed {
			t.Errorf("%+v: failed with %+v, the call on bytes with %+v", in, gotFailed, wantFailed)
			continue
		}
		if gotFailed != nil {
			continue
		}
		var want float64
		if err := wire.Unmarshal(res, &want); err != nil {
			t.Fatal(err)
		}
		if got != bits(want) {
			t.Errorf("%+v: %v, the call on bytes %v", in, math.Float64frombits(got), want)
		}
	}
	if got, failed := function(t, "params.int").Scalars([]uint64{uint64(1 << 63)}); failed != nil || int64(got) != math.MinInt64 {
		t.Errorf("an int64: %d, %+v", int64(got), failed)
	}
	if got, failed := function(t, "params.bool").Scalars([]uint64{bits(math.NaN())}); failed != nil || got != 1 {
		t.Errorf("a bool: %d, %+v", got, failed)
	}
	if _, failed := f.Scalars([]uint64{1, 2}); failed == nil || failed.Kind != funcs.Internal {
		t.Errorf("fewer values than parameters: %+v", failed)
	}
}

// scalars and packed are a call each way, with a panic as the adapter
// catches it.
func scalars(f funcs.Func, slots []uint64) (res uint64, failed *funcs.Failure) {
	defer func() {
		if recover() != nil {
			failed = &funcs.Failure{Kind: funcs.Internal}
		}
	}()
	return f.Scalars(slots)
}

func packed(f funcs.Func, args []byte) (res []byte, failed *funcs.Failure) {
	defer func() {
		if recover() != nil {
			failed = &funcs.Failure{Kind: funcs.Internal}
		}
	}()
	return f.Call(context.Background(), args, nil)
}

// Calls with numbers alone from many threads at once each get their own
// answer: a frame is one call's.
func TestNumbersAloneAtTheSameTime(t *testing.T) {
	f := function(t, "params.numbers")
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 2000 {
				a, x := int64(g*10000+i), float64(i)/8
				got, failed := f.Scalars([]uint64{uint64(a), 0, bits(x), 0, 0, 0, 0, 0})
				if failed != nil || math.Float64frombits(got) != float64(a)+x {
					t.Errorf("%d and %v: %v, %+v", a, x, math.Float64frombits(got), failed)
					return
				}
			}
		}()
	}
	wg.Wait()
}

package wire

import (
	"encoding/json"
	"math"
	"math/rand"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"
)

type order struct {
	ID       int64             `json:"id"`
	Customer string            `json:"customer"`
	Total    float64           `json:"total"`
	Paid     bool              `json:"paid"`
	Lines    []orderLine       `json:"lines"`
	Labels   map[string]string `json:"labels"`
	Ship     *address          `json:"ship"`
	Note     string            `json:"note,omitempty"`
	Raw      []byte            `json:"raw"`
	Extra    any               `json:"extra"`
	Hidden   string            `json:"-"`
	NoTag    int
	internal int
}

type orderLine struct {
	SKU   string  `json:"sku"`
	Qty   uint32  `json:"qty"`
	Price float32 `json:"price"`
}

type address struct {
	City string `json:"city"`
	Zip  string `json:"zip,omitzero"`
}

// decoded is b as Unmarshal reads it with no type to fill.
func decoded(t *testing.T, b []byte) any {
	t.Helper()
	var v any
	if err := Unmarshal(b, &v); err != nil {
		t.Fatalf("what Marshal wrote does not decode: %v", err)
	}
	return v
}

func TestMarshalValues(t *testing.T) {
	when := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	seven := 7
	cases := []struct {
		name string
		in   any
		want any
	}{
		{"nil", nil, nil},
		{"bool", true, true},
		{"int", -3, int64(-3)},
		{"an integer stays one", int8(5), int64(5)},
		{"uint", uint16(9), int64(9)},
		{"an unsigned beyond int64", uint64(math.MaxUint64), float64(math.MaxUint64)},
		{"a float stays one", 2.0, 2.0},
		{"float32", float32(0.5), 0.5},
		{"string", "cairo", "cairo"},
		{"binary", []byte{0, 255, 1}, "\x00\xff\x01"},
		{"nil bytes", []byte(nil), nil},
		{"pointer", &seven, int64(7)},
		{"nil pointer", (*int)(nil), nil},
		{"list", []int{1, 2}, []any{int64(1), int64(2)}},
		{"array", [2]string{"a", "b"}, []any{"a", "b"}},
		{"a nil slice is an empty array", []string(nil), []any{}},
		{"a nil map is an empty array", map[string]int(nil), []any{}},
		{"map", map[string]int{"b": 2, "a": 1}, map[string]any{"a": int64(1), "b": int64(2)}},
		{"integer keys", map[int]string{10: "x", 9: "y"}, map[string]any{"10": "x", "9": "y"}},
		{"raw", Raw(Encode("as it is")), "as it is"},
		{"empty raw", Raw(nil), nil},
		{"json text", json.RawMessage(`{"a":[1]}`), map[string]any{"a": []any{float64(1)}}},
		{"MarshalJSON", when, "2026-12-06T10:00:00Z"},
		{"MarshalText", netip.MustParseAddr("10.0.0.1"), "10.0.0.1"},
		{"any", []any{1, "x", nil, 1.5}, []any{int64(1), "x", nil, 1.5}},
		{"struct", address{City: "Cairo"}, map[string]any{"city": "Cairo"}},
		{"omitzero keeps what is set", address{City: "Giza", Zip: "12511"}, map[string]any{"city": "Giza", "zip": "12511"}},
	}
	for _, c := range cases {
		b, err := Marshal(c.in)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := decoded(t, b); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %#v, want %#v", c.name, got, c.want)
		}
	}
}

// A struct is written by its json tags, in the order of its fields.
func TestMarshalStruct(t *testing.T) {
	b, err := Marshal(order{ID: 7, Customer: "Mona", Hidden: "no", NoTag: 3, internal: 1})
	if err != nil {
		t.Fatal(err)
	}
	want := AppendMap(nil, 10)
	want = AppendInt(AppendKey(want, "id"), 7)
	want = AppendString(AppendKey(want, "customer"), "Mona")
	want = AppendFloat(AppendKey(want, "total"), 0)
	want = AppendBool(AppendKey(want, "paid"), false)
	want = AppendList(AppendKey(want, "lines"), 0)
	want = AppendList(AppendKey(want, "labels"), 0)
	want = AppendNull(AppendKey(want, "ship"))
	want = AppendNull(AppendKey(want, "raw"))
	want = AppendNull(AppendKey(want, "extra"))
	want = AppendInt(AppendKey(want, "NoTag"), 3)
	if string(b) != string(want) {
		t.Fatalf("got %q\nwant %q", b, want)
	}
}

type embedded struct {
	address
	*orderLine
	Name string `json:"name"`
}

type stamp struct{ n int }

func (s *stamp) MarshalJSON() ([]byte, error) { return json.Marshal(s.n * 2) }

func TestMarshalEmbeddedAndPointerMethods(t *testing.T) {
	b, err := Marshal(embedded{address: address{City: "Luxor"}, Name: "x"})
	if err != nil {
		t.Fatal(err)
	}
	// The fields of the embedded pointer that is nil are left out.
	if got, want := decoded(t, b), (map[string]any{"city": "Luxor", "name": "x"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
	// A method of the pointer writes a value that has an address.
	b, err = Marshal(&struct {
		At stamp `json:"at"`
	}{stamp{21}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := decoded(t, b), (map[string]any{"at": float64(42)}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
}

type loop struct {
	Next *loop `json:"next"`
}

func TestMarshalRefuses(t *testing.T) {
	round := &loop{}
	round.Next = round
	deep := any(1)
	for range MaxDepth + 1 {
		deep = []any{deep}
	}
	cases := map[string]any{
		"a channel":            make(chan int),
		"a function":           func() {},
		"a field with no form": struct{ C complex128 }{},
		"a key with no form":   map[float64]int{1: 1},
		"a value in a loop":    round,
		"too deep":             deep,
	}
	for name, v := range cases {
		if _, err := Marshal(v); err == nil {
			t.Errorf("%s was written", name)
		}
	}
	fits := any(1)
	for range MaxDepth {
		fits = []any{fits}
	}
	if _, err := Marshal(fits); err != nil {
		t.Errorf("a value of MaxDepth: %v", err)
	}
}

func randomOrder(r *rand.Rand) order {
	word := func() string {
		b := make([]byte, r.Intn(12))
		for i := range b {
			b[i] = byte('a' + r.Intn(26))
		}
		return string(b)
	}
	o := order{ID: r.Int63() - r.Int63(), Customer: word(), Total: r.NormFloat64() * 1000, Paid: r.Intn(2) == 0, NoTag: r.Intn(100)}
	for range r.Intn(5) {
		o.Lines = append(o.Lines, orderLine{SKU: word(), Qty: r.Uint32(), Price: float32(r.Intn(1000)) / 4})
	}
	if r.Intn(2) == 0 {
		o.Labels = map[string]string{}
		for range r.Intn(4) {
			o.Labels[word()] = word()
		}
	}
	if r.Intn(2) == 0 {
		o.Ship = &address{City: word(), Zip: word()}
	}
	if r.Intn(2) == 0 {
		o.Note = word()
	}
	if r.Intn(2) == 0 {
		o.Extra = []any{word(), r.Intn(9), map[string]any{word(): nil}}
	}
	return o
}

// normal is v with what JSON cannot tell apart made the same: every number
// a float64, and null where JSON has it for a slice or a map that is nil.
func normal(v any) any {
	switch v := v.(type) {
	case int64:
		return float64(v)
	case []any:
		if len(v) == 0 {
			return nil
		}
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = normal(x)
		}
		return out
	case map[string]any:
		if len(v) == 0 {
			return nil
		}
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[k] = normal(x)
		}
		return out
	}
	return v
}

// PHP gets the same array from a result written directly as it got from the
// result's JSON, apart from what JSON loses.
func TestMarshalAgreesWithJSON(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for i := 0; i < 500; i++ {
		o := randomOrder(r)
		b, err := Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		text, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		var want any
		if err := json.Unmarshal(text, &want); err != nil {
			t.Fatal(err)
		}
		if got := normal(decoded(t, b)); !reflect.DeepEqual(got, normal(want)) {
			t.Fatalf("order %d:\n got %#v\nwant %#v", i, got, want)
		}
	}
}

// What Marshal wrote, Unmarshal reads back into the same type.
func TestMarshalRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	for i := 0; i < 500; i++ {
		o := randomOrder(r)
		o.Extra = nil // an interface comes back as Go's plain types
		b, err := Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		var back order
		if err := Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		if len(back.Lines) == 0 {
			back.Lines = o.Lines // nil was written as the empty array
		}
		if len(back.Labels) == 0 {
			back.Labels = o.Labels
		}
		if !reflect.DeepEqual(back, o) {
			t.Fatalf("order %d:\n got %#v\nwant %#v", i, back, o)
		}
	}
}

// Bytes from anywhere fill a typed value or are refused: the decoder never
// reads past them, panics or loops.
func FuzzUnmarshal(f *testing.F) {
	seed, _ := Marshal(randomOrder(rand.New(rand.NewSource(3))))
	f.Add(seed)
	f.Add([]byte{TagMap, 1, 0, 0, 0})
	f.Add(Encode(map[string]any{"lines": []any{nil, map[string]any{"qty": -1}}, "ship": "x"}))
	f.Fuzz(func(t *testing.T, b []byte) {
		var o order
		_ = Unmarshal(b, &o)
		var l []orderLine
		_ = Unmarshal(b, &l)
	})
}

// What decodes is written again as a value that decodes to the same.
func FuzzMarshal(f *testing.F) {
	f.Add(Encode(map[string]any{"a": []any{int64(1), "x", nil, 1.5}}))
	f.Add([]byte{TagList, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		var v any
		if Unmarshal(b, &v) != nil {
			return
		}
		out, err := Marshal(v)
		if err != nil {
			t.Fatalf("a value that decoded is not written: %v", err)
		}
		var back any
		if err := Unmarshal(out, &back); err != nil {
			t.Fatalf("what Marshal wrote does not decode: %v", err)
		}
		if !same(normal(v), normal(back)) {
			t.Fatalf("got %#v, want %#v", back, v)
		}
	})
}

// same is reflect.DeepEqual with a NaN equal to itself.
func same(x, y any) bool {
	if fx, ok := x.(float64); ok {
		fy, ok := y.(float64)
		return ok && (fx == fy || math.IsNaN(fx) && math.IsNaN(fy))
	}
	lx, isList := x.([]any)
	if ly, ok := y.([]any); isList && ok && len(lx) == len(ly) {
		for i := range lx {
			if !same(lx[i], ly[i]) {
				return false
			}
		}
		return true
	}
	mx, isMap := x.(map[string]any)
	if my, ok := y.(map[string]any); isMap && ok && len(mx) == len(my) {
		for k := range mx {
			if _, has := my[k]; !has || !same(mx[k], my[k]) {
				return false
			}
		}
		return true
	}
	return !isList && !isMap && reflect.DeepEqual(x, y)
}

type item struct {
	ID    int64   `json:"id"`
	Name  string  `json:"name"`
	Price float64 `json:"price"`
	Stock int     `json:"stock"`
}

func items(n int) []item {
	out := make([]item, n)
	for i := range out {
		out[i] = item{ID: int64(i), Name: strings.Repeat("x", 12), Price: 9.5, Stock: i}
	}
	return out
}

func BenchmarkMarshal50Items(b *testing.B) {
	v, buf := items(50), make([]byte, 0, 4096)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		buf, _ = AppendMarshal(buf[:0], v)
	}
}

func BenchmarkJSON50Items(b *testing.B) {
	v, buf := items(50), make([]byte, 0, 4096)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		raw, _ := json.Marshal(v)
		buf = AppendJSON(buf[:0], raw)
	}
}

package wire

import (
	"bytes"
	"errors"
	"math/rand"
	"reflect"
	"testing"
)

// walked reads b into v with the reader's value() alone, which knows every
// case and is what a decoder made for a type hands the rare ones to.
func walked(b []byte, v any) error {
	r := reader{b: b}
	if err := r.value(reflect.ValueOf(v).Elem(), 0); err != nil {
		return err
	}
	if r.i != len(r.b) {
		return errors.New("wire: bytes left after the value")
	}
	return nil
}

// agree fails unless the decoder made for T reads b as the walk does: into
// the same value, or refused with the same words.
func agree[T any](t *testing.T, b []byte) {
	t.Helper()
	var got, want T
	gotErr, wantErr := Unmarshal(b, &got), walked(b, &want)
	if (gotErr == nil) != (wantErr == nil) || gotErr != nil && gotErr.Error() != wantErr.Error() {
		t.Fatalf("%T from %x: %v, and the walk: %v", got, b, gotErr, wantErr)
	}
	if gotErr != nil {
		return
	}
	gotBytes, gotErr := Marshal(got)
	wantBytes, wantErr := Marshal(want)
	if (gotErr == nil) != (wantErr == nil) || !bytes.Equal(gotBytes, wantBytes) {
		t.Fatalf("%T from %x:\n got %#v\nwant %#v", got, b, got, want)
	}
}

type node struct {
	Name string `json:"name"`
	Next *node  `json:"next"`
	Kids []node `json:"kids"`
	By   map[string]*node
}

type narrow struct {
	I8   int8    `json:"i8"`
	U16  uint16  `json:"u16"`
	I    int     `json:"i"`
	U    uint    `json:"u"`
	F32  float32 `json:"f32"`
	Pair [2]int  `json:"pair"`
	Name string  `json:"name"`
	NAME string
	Raw  Raw `json:"raw"`
}

// agreeOnAll holds every type of the tests to agree on b.
func agreeOnAll(t *testing.T, b []byte) {
	t.Helper()
	agree[order](t, b)
	agree[callArgs](t, b)
	agree[streamArgs](t, b)
	agree[node](t, b)
	agree[narrow](t, b)
	agree[[]orderLine](t, b)
	agree[map[string][]string](t, b)
	agree[*address](t, b)
	agree[[]any](t, b)
	agree[any](t, b)
	agree[float64](t, b)
	agree[int64](t, b)
	agree[string](t, b)
	agree[bool](t, b)
}

// inputs is values that fit the types of the tests and values that do not.
func inputs(t *testing.T) [][]byte {
	t.Helper()
	var out [][]byte
	for _, v := range vectors(t) {
		out = append(out, v.bytes)
	}
	r := rand.New(rand.NewSource(11))
	for range 200 {
		out = append(out, mustMarshal(t, randomOrder(r)))
	}
	deep := &node{Name: "a", Next: &node{Name: "b", Kids: []node{{Name: "c"}, {}}}, By: map[string]*node{"k": {Name: "d"}, "nil": nil}}
	out = append(out, mustMarshal(t, deep),
		mustMarshal(t, narrow{I8: -8, U16: 16, I: -1, U: 1, F32: 1.5, Pair: [2]int{1, 2}, Name: "n", NAME: "N"}),
		mustMarshal(t, callArgs{Target: "db", Timeout: 2.5, Retries: 3, Verify: true, Tags: []string{"a"}, Headers: map[string][]string{"A": {"b"}},
			TLS: &tlsArgs{CAFile: "/ca"}, Body: []byte{0, 1}, Extra: []any{int64(1), "x"}}),
		Encode(map[string]any{"ID": int64(1), "CUSTOMER": "upper", "customer": "lower", "nope": []any{int64(1)}, "Name": "n", "NAME": "N", "name": "n"}),
		Encode(map[string]any{"id": "text", "total": int64(3), "paid": int64(1), "lines": map[string]any{}, "ship": []any{}}),
		Encode(map[string]any{"i8": int64(300), "u16": int64(-1), "i": 2.0, "u": 2.5, "f32": int64(7), "pair": []any{int64(1), int64(2)}}),
		Encode(map[string]any{"total": nil, "lines": nil, "ship": nil, "labels": nil, "extra": nil, "raw": ""}),
		// A key twice: the second value is read over the first.
		append(append([]byte{TagMap, 2, 0, 0, 0}, Encode(map[string]any{"ship": map[string]any{"city": "a"}})[5:]...),
			Encode(map[string]any{"ship": map[string]any{"zip": "1"}})[5:]...),
	)
	return out
}

// A decoder made for a type reads what the walk reads and refuses what it
// refuses, in the same words: values that fit, values that do not, every
// one of them cut short at each byte, and every one with bytes changed.
func TestDecodersAgreeWithTheWalk(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	for _, b := range inputs(t) {
		agreeOnAll(t, b)
		for n := 0; n < len(b) && n < 400; n++ {
			agreeOnAll(t, b[:n])
		}
		for range 50 {
			changed := bytes.Clone(b)
			for range 1 + r.Intn(3) {
				if len(changed) > 0 {
					changed[r.Intn(len(changed))] = byte(r.Intn(256))
				}
			}
			agreeOnAll(t, changed)
		}
	}
}

// The same on bytes from anywhere.
func FuzzDecoders(f *testing.F) {
	f.Add(Encode(map[string]any{"lines": []any{nil, map[string]any{"qty": -1}}, "ship": "x", "name": "n", "kids": []any{map[string]any{}}}))
	f.Add([]byte{TagMap, 1, 0, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) { agreeOnAll(t, b) })
}

// What Unmarshal fills shares no memory with the bytes it read: a native
// function reads its arguments in memory that its PHP thread packs the next
// call into (internal/funcs). Only a Raw is a slice of them, which no type
// of an app can have.
func TestUnmarshalKeepsNothingOfItsBytes(t *testing.T) {
	check := func(fill func(b []byte) (any, error)) {
		t.Helper()
		for _, b := range inputs(t) {
			mine := bytes.Clone(b)
			got, err := fill(mine)
			if err != nil {
				continue
			}
			for i := range mine {
				mine[i] ^= 0xff
			}
			want, _ := fill(b)
			gotBytes, _ := Marshal(got)
			wantBytes, _ := Marshal(want)
			if !bytes.Equal(gotBytes, wantBytes) {
				t.Fatalf("%T from %x changed with the bytes it was read from:\n got %#v\nwant %#v", got, b, got, want)
			}
		}
	}
	check(func(b []byte) (any, error) { var v order; return &v, Unmarshal(b, &v) })
	check(func(b []byte) (any, error) { var v callArgs; return &v, Unmarshal(b, &v) })
	check(func(b []byte) (any, error) { var v node; return &v, Unmarshal(b, &v) })
	check(func(b []byte) (any, error) { var v any; return &v, Unmarshal(b, &v) })
	check(func(b []byte) (any, error) { var v map[string][]string; return &v, Unmarshal(b, &v) })
}

type point4 struct {
	A float64 `json:"a"`
	B float64 `json:"b"`
	C float64 `json:"c"`
	D float64 `json:"d"`
}

// The decoder made for a type against the walk: an argument of four floats
// and an order.
func BenchmarkDecoder(b *testing.B) {
	floats, _ := Marshal(point4{1.5, 2.5, 3.5, 4.5})
	anOrder, _ := Marshal(randomOrder(rand.New(rand.NewSource(3))))
	b.Run("floats/walk", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var v point4
			if err := walked(floats, &v); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("floats/made once", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var v point4
			if err := Unmarshal(floats, &v); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("order/walk", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var v order
			if err := walked(anOrder, &v); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("order/made once", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var v order
			if err := Unmarshal(anOrder, &v); err != nil {
				b.Fatal(err)
			}
		}
	})
}

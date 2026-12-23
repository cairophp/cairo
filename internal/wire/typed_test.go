package wire

import (
	"bytes"
	"math/rand"
	"reflect"
	"testing"
)

// upper is written by a method of its pointer, which Marshal calls only
// where the value has an address.
type upper struct{ S string }

func (u *upper) MarshalText() ([]byte, error) { return bytes.ToUpper([]byte(u.S)), nil }

type holds struct {
	In   upper
	Ptr  *upper
	List []upper
	Map  map[string]upper
	Any  any
	Arr  [2]upper
}

// writesAlike fails unless an Encoder writes v as Marshal does.
func writesAlike[T any](t *testing.T, v T) {
	t.Helper()
	want, wantErr := Marshal(v)
	got, gotErr := EncoderOf[T]().Append(nil, &v)
	if (wantErr == nil) != (gotErr == nil) || !bytes.Equal(got, want) {
		t.Errorf("%T: an Encoder wrote % x (%v), Marshal % x (%v)", v, got, gotErr, want, wantErr)
	}
}

func TestEncoderWritesAsMarshal(t *testing.T) {
	u := upper{"abc"}
	writesAlike(t, u)
	writesAlike(t, &u)
	writesAlike(t, (*upper)(nil))
	writesAlike(t, []upper{u})
	writesAlike(t, [1]upper{u})
	writesAlike(t, map[string]upper{"k": u})
	writesAlike(t, holds{In: u, Ptr: &u, List: []upper{u}, Map: map[string]upper{"k": u}, Any: u, Arr: [2]upper{u, u}})
	writesAlike(t, &holds{In: u, Any: &u})
	writesAlike[any](t, nil)
	writesAlike[any](t, u)
	writesAlike[any](t, holds{In: u})
	writesAlike(t, struct{}{})
	writesAlike(t, point4{1, 2, 3, 4})
	writesAlike(t, 7)
	writesAlike(t, "text")
	writesAlike(t, Raw(nil))
	writesAlike(t, make(chan int))
	r := rand.New(rand.NewSource(11))
	for range 100 {
		o := randomOrder(r)
		writesAlike(t, o)
		writesAlike(t, &o)
		writesAlike[any](t, o)
	}
}

func TestAddressCounts(t *testing.T) {
	for _, c := range []struct {
		v    any
		want bool
	}{
		{upper{}, true},
		{holds{}, true},
		{[2]upper{}, true},
		{struct{ X struct{ U upper } }{}, true},
		{&upper{}, false},
		{[]upper{}, false},
		{map[string]upper{}, false},
		{struct{ P *upper }{}, false},
		{order{}, false},
		{point4{}, false},
	} {
		if got := addressCounts(reflect.TypeOf(c.v)); got != c.want {
			t.Errorf("%T: %v, want %v", c.v, got, c.want)
		}
	}
}

func TestDecoderReadsAsUnmarshal(t *testing.T) {
	d := DecoderOf[order]()
	for _, b := range inputs(t) {
		var want, got order
		wantErr, gotErr := Unmarshal(b, &want), d.Unmarshal(b, &got)
		if (wantErr == nil) != (gotErr == nil) || !reflect.DeepEqual(got, want) {
			t.Fatalf("% x: a Decoder read %+v (%v), Unmarshal %+v (%v)", b, got, gotErr, want, wantErr)
		}
	}
}

// What a function's call does to its argument and its result, with the
// table asked for each call and with the two found once.
func BenchmarkTyped(b *testing.B) {
	floats, _ := Marshal(point4{1.5, 2.5, 3.5, 4.5})
	anOrder, _ := Marshal(randomOrder(rand.New(rand.NewSource(3))))
	out := make([]byte, 0, 4096)
	b.Run("floats/each call", func(b *testing.B) { eachCall[point4](b, floats, out) })
	b.Run("floats/found once", func(b *testing.B) { foundOnce[point4](b, floats, out) })
	b.Run("order/each call", func(b *testing.B) { eachCall[order](b, anOrder, out) })
	b.Run("order/found once", func(b *testing.B) { foundOnce[order](b, anOrder, out) })
}

func eachCall[T any](b *testing.B, in, out []byte) {
	b.ReportAllocs()
	for range b.N {
		var v T
		if err := Unmarshal(in, &v); err != nil {
			b.Fatal(err)
		}
		if _, err := AppendMarshal(out, v); err != nil {
			b.Fatal(err)
		}
	}
}

func foundOnce[T any](b *testing.B, in, out []byte) {
	b.ReportAllocs()
	d, e := DecoderOf[T](), EncoderOf[T]()
	v := new(T)
	for range b.N {
		if err := d.Unmarshal(in, v); err != nil {
			b.Fatal(err)
		}
		if _, err := e.Append(out, v); err != nil {
			b.Fatal(err)
		}
		*v = *new(T)
	}
}

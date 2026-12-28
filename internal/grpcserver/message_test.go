package grpcserver

import (
	"math"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/cairophp/cairo/internal/wire"
)

// A type that pbwire converts and one that it leaves to protojson (Order
// has a Timestamp) both make the round trip through PHP's array.
func TestMessageRoundTrip(t *testing.T) {
	for name, value := range map[protoreflect.FullName]map[string]any{
		"shop.v1.Item":  {"sku": "a-1", "qty": "7", "blob": "aGk="},
		"shop.v1.Order": {"id": "7", "createdAt": "2026-11-22T10:00:00Z", "items": []any{map[string]any{"sku": "a-1"}}},
	} {
		m := NewMessage(describe(t, "../../codegen/testdata/shop.proto", name))
		if direct := m.plan != nil; direct != (name == "shop.v1.Item") {
			t.Errorf("%s: converted directly is %v", name, direct)
		}
		data, err := m.FromPHP(wire.Encode(value))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		array, err := m.ToPHP(nil, data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		again, err := m.FromPHP(array)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		a, b := dynamicpb.NewMessage(m.desc), dynamicpb.NewMessage(m.desc)
		if proto.Unmarshal(data, a) != nil || proto.Unmarshal(again, b) != nil || !proto.Equal(a, b) || len(data) == 0 {
			t.Errorf("%s: %x came back as %x", name, data, again)
		}
	}
}

// PHP has one empty array, takes an array with the keys 0, 1, 2, ... for a
// list, and has floats that JSON has no number for. The proto says what each
// is, for a message that pbwire converts and for one that it leaves to
// protojson.
func TestMessageTakesPHPsArrays(t *testing.T) {
	kinds := describe(t, "../pbwire/testdata/kinds.proto", "kinds.All")
	event := describe(t, "../../codegen/testdata/known.proto", "known.v1.Event")
	odd := map[string]any{
		"fDouble": math.NaN(), "fFloat": math.Inf(-1), "rDouble": []any{1.5, math.Inf(1)},
		"fMsg": []any{}, "mString": []any{}, "mInt32": []any{"a", "b"},
	}
	const want = `{"fDouble":"NaN", "fFloat":"-Infinity", "rDouble":[1.5, "Infinity"],
		"fMsg":{}, "mInt32":{"0":"a", "1":"b"}}`
	for _, c := range []struct {
		m     Message
		value map[string]any
		want  string
	}{
		{NewMessage(kinds), odd, want},
		{Message{desc: kinds}, odd, want},
		{NewMessage(event), map[string]any{"extra": []any{}, "nothing": []any{}, "named": []any{}, "list": []any{}, "value": []any{}},
			`{"extra":{}, "nothing":{}, "list":[], "value":[]}`},
		{NewMessage(event), map[string]any{"extra": []any{"x"}, "rows": []any{[]any{}, map[string]any{"a": []any{}}}},
			`{"extra":{"0":"x"}, "rows":[{}, {"a":[]}]}`},
		{NewMessage(event), map[string]any{"ratio": math.NaN(), "score": math.Inf(1), "weight": 0.5}, `{"ratio":"NaN", "score":"Infinity", "weight":0.5}`},
	} {
		data, err := c.m.FromPHP(wire.Encode(c.value))
		if err != nil {
			t.Errorf("%v: %v", c.value, err)
			continue
		}
		have, want := dynamicpb.NewMessage(c.m.desc), dynamicpb.NewMessage(c.m.desc)
		if err := protojson.Unmarshal([]byte(c.want), want); err != nil {
			t.Fatal(err)
		}
		if err := proto.Unmarshal(data, have); err != nil || !proto.Equal(have, want) {
			t.Errorf("%v became %v (%v), want %v", c.value, have, err, want)
		}
	}
}

// A handler that returns nothing, null or PHP's empty array sends the message
// with nothing set, whatever the message is. In a google.protobuf.Value the
// two are values.
func TestMessageOfNothing(t *testing.T) {
	const known = "../../codegen/testdata/known.proto"
	for _, name := range []protoreflect.FullName{
		"known.v1.Event", "google.protobuf.Struct", "google.protobuf.Empty", "google.protobuf.StringValue",
		"google.protobuf.Timestamp", "google.protobuf.ListValue", "google.protobuf.Any",
	} {
		m := NewMessage(describe(t, known, name))
		for _, value := range []wire.Raw{nil, wire.Encode(nil), wire.Encode([]any{})} {
			if data, err := m.FromPHP(value); err != nil || len(data) != 0 {
				t.Errorf("%s of %x: %x, %v: want no bytes", name, []byte(value), data, err)
			}
		}
	}
	m := NewMessage(describe(t, known, "google.protobuf.Value"))
	for want, value := range map[string]wire.Raw{"null": wire.Encode(nil), "[]": wire.Encode([]any{})} {
		data, err := m.FromPHP(value)
		if err != nil {
			t.Fatal(err)
		}
		out := dynamicpb.NewMessage(m.desc)
		if err := proto.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
		if text, err := protojson.Marshal(out); err != nil || string(text) != want {
			t.Errorf("a Value of %s became %s, %v", want, text, err)
		}
	}
}

// What protojson refuses is an error either way, in protojson's words.
func TestMessageErrors(t *testing.T) {
	m := NewMessage(describe(t, "../../codegen/testdata/shop.proto", "shop.v1.Item"))
	if _, err := m.FromPHP(wire.Encode(map[string]any{"nobody": 1})); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("an unknown field: %v", err)
	}
	if _, err := m.FromPHP(wire.Encode(map[string]any{"sku": "\xff"})); err == nil {
		t.Error("a string that is not UTF-8 was encoded")
	}
	if _, err := m.ToPHP(nil, []byte{0x0a, 0x05, 'c', 'u', 't'}); err == nil {
		t.Error("a message cut short was decoded")
	}
}

// protobuf-go panics on a map entry whose key comes again with another wire
// type. Such bytes from a client are an error, not the end of the server.
func TestMessageDamagedMapEntry(t *testing.T) {
	entry := protowire.AppendString(protowire.AppendTag(nil, 1, protowire.BytesType), "k")
	entry = protowire.AppendFixed64(protowire.AppendTag(entry, 1, protowire.Fixed64Type), 9)
	data := protowire.AppendBytes(protowire.AppendTag(nil, 3, protowire.BytesType), entry) // Order.tags
	for _, name := range []protoreflect.FullName{"shop.v1.Order", "kinds.Tagged"} {
		path := "../../codegen/testdata/shop.proto"
		if name == "kinds.Tagged" {
			path = "../pbwire/testdata/kinds.proto"
		}
		m := NewMessage(describe(t, path, name))
		if _, err := m.ToPHP(nil, data); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
}

// What one message costs between the bytes on the wire and PHP's array,
// converted directly and through protojson.
func BenchmarkMessage(b *testing.B) {
	desc := describe(b, "../../examples/greeter/proto/helloworld.proto", "helloworld.HelloReply")
	value := wire.Encode(map[string]any{"message": "bench 57", "remaining": 0})
	for name, m := range map[string]Message{"direct": NewMessage(desc), "protojson": {desc: desc}} {
		data, err := m.FromPHP(value)
		if err != nil {
			b.Fatal(err)
		}
		b.Run("fromPHP/"+name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := m.FromPHP(value); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("toPHP/"+name, func(b *testing.B) {
			b.ReportAllocs()
			var buf []byte
			for i := 0; i < b.N; i++ {
				if buf, err = m.ToPHP(buf[:0], data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

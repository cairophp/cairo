package grpcserver

import (
	"bytes"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
)

// A message's array has every field of every message in it, so a few bytes
// can be a large array. One that would take too much of a PHP thread's
// memory is refused with RESOURCE_EXHAUSTED, whichever way it is converted.
func TestMessageTooLargeForPHP(t *testing.T) {
	desc := describe(t, "../pbwire/testdata/kinds.proto", "kinds.All")
	empty := func(field protowire.Number) []byte {
		return protowire.AppendBytes(protowire.AppendTag(nil, field, protowire.BytesType), nil)
	}
	var entries []byte // of m_int64: a key each and no value
	for key := uint64(1); key <= 100_000; key++ {
		entry := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), key)
		entries = protowire.AppendBytes(protowire.AppendTag(entries, 43, protowire.BytesType), entry)
	}
	large := map[string][]byte{
		"a list of empty messages": bytes.Repeat(empty(33), 100_000),
		"a map of empty messages":  entries,
		"a packed list of int64":   protowire.AppendBytes(protowire.AppendTag(nil, 24, protowire.BytesType), bytes.Repeat([]byte{100}, 1<<20)),
	}
	text := protowire.AppendBytes(protowire.AppendTag(nil, 14, protowire.BytesType), bytes.Repeat([]byte{'x'}, 3<<20))
	for way, m := range map[string]Message{"direct": NewMessage(desc), "protojson": {desc: desc}} {
		for name, data := range large {
			if _, err := m.ToPHP(nil, data); status.Code(err) != codes.ResourceExhausted {
				t.Errorf("%s, %s of %d bytes: %v, want RESOURCE_EXHAUSTED", way, name, len(data), err)
			}
		}
		if _, err := m.ToPHP(nil, text); err != nil {
			t.Errorf("%s, a string of 3 MiB: %v", way, err)
		}
	}
}

// A message nested deeper than PHP decodes JSON text is refused, and one
// nested deeper than the binary form goes is not.
func TestMessageNestedTooDeepForPHP(t *testing.T) {
	m := NewMessage(describe(t, "../pbwire/testdata/kinds.proto", "kinds.All"))
	nested := func(n int) []byte {
		var data []byte
		for range n {
			data = protowire.AppendBytes(protowire.AppendTag(nil, 18, protowire.BytesType), data) // f_self
		}
		return data
	}
	if _, err := m.ToPHP(nil, nested(400)); err != nil {
		t.Errorf("400 levels: %v", err)
	}
	if _, err := m.ToPHP(nil, nested(600)); status.Code(err) != codes.ResourceExhausted {
		t.Errorf("600 levels: %v, want RESOURCE_EXHAUSTED", err)
	}
}

package wire

import (
	"strings"
	"testing"
)

type base struct {
	ID int `json:"id"`
}

type withBase struct {
	*base
	Name string `json:"name"`
}

type Base struct {
	ID int `json:"id"`
}

type WithBase struct {
	*Base
	Name string `json:"name"`
}

// A field promoted from an embedded pointer is filled through it, which is
// made where it is nil, as encoding/json does; behind an unexported one it
// is an error, not a panic.
func TestDecodeThroughAnEmbeddedPointer(t *testing.T) {
	raw := AppendString(AppendKey(AppendInt(AppendKey(AppendMap(nil, 2), "id"), 7), "name"), "x")
	var got WithBase
	if err := Unmarshal(raw, &got); err != nil || got.Base == nil || got.ID != 7 || got.Name != "x" {
		t.Errorf("got %+v, %v", got, err)
	}
	var got2 WithBase
	if err := DecoderOf[WithBase]().Unmarshal(raw, &got2); err != nil || got2.Base == nil || got2.ID != 7 {
		t.Errorf("typed decoder: got %+v, %v", got2, err)
	}
	var hidden withBase
	if err := Unmarshal(raw, &hidden); err == nil || hidden.base != nil {
		t.Errorf("unexported embedded pointer: got %+v, %v; want an error", hidden, err)
	}
}

// A byte array is a string, both ways.
func TestByteArrayIsAString(t *testing.T) {
	sum := [4]byte{1, 2, 3, 4}
	b, err := Marshal(sum)
	if err != nil {
		t.Fatal(err)
	}
	var back [4]byte
	if err := Unmarshal(b, &back); err != nil || back != sum {
		t.Errorf("got %v, %v", back, err)
	}
	if string(b) != string(AppendBytes(nil, sum[:])) {
		t.Errorf("encoded as %q, want a string", b)
	}
	var short [3]byte
	if err := Unmarshal(b, &short); err == nil {
		t.Error("a string of 4 bytes fit an array of 3")
	}
}

// What did not fit is named by its kind, never shown: an argument's value
// can be a client's.
func TestErrorsRepeatNoValue(t *testing.T) {
	var small int8
	if err := Unmarshal(AppendInt(nil, 987654), &small); err == nil || strings.Contains(err.Error(), "987654") {
		t.Errorf("got %v, want an error without the value", err)
	}
	var v struct {
		X int `json:"x"`
	}
	if err := Unmarshal(AppendJSON(nil, []byte(`{"x":"secret-value"}`)), &v); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("got %v, want an error without the value", err)
	}
}

// A value that holds itself ends at MaxDepth, with an error.
func TestMarshalOfACycleEnds(t *testing.T) {
	var x any
	x = &x
	if _, err := Marshal(x); err == nil {
		t.Error("a value that holds itself was encoded")
	}
}

// A length of 4 GiB has no form in the format: it is refused, never cut.
func TestLengthPast32BitsIsRefused(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a length of 4 GiB was written")
		}
	}()
	length(1 << 32)
}

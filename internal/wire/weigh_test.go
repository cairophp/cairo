package wire

import (
	"bytes"
	"errors"
	"testing"
)

// What Fits takes a value to be is what PHP 8.6 was measured to take for it
// (memory_get_usage() around the value), or somewhat more.
func TestFitsMeasuresAsPHPDoes(t *testing.T) {
	nine := map[string]any{"aa": 1, "bb": 2, "cc": 3, "dd": 4, "ee": 5, "ff": 6, "gg": 7, "hh": 8, "ii": 9}
	for _, c := range []struct {
		name     string
		value    any
		measured int
	}{
		{"an empty list", []any{}, 56},
		{"a list of one", []any{1}, 216},
		{"a list of nine", []any{1, 2, 3, 4, 5, 6, 7, 8, 9}, 376},
		{"a map of one", map[string]any{"ab": 1}, 408},
		{"a map of nine", nine, 984},
		{"a string of ten", "0123456789", 40},
		{"a string of two", "ab", 32},
		{"a string of one, which PHP shares", "a", 0},
	} {
		v := Encode(c.value)
		if err := Fits(v, c.measured*5/4); err != nil {
			t.Errorf("%s: taken for more than a quarter over the %d bytes it takes", c.name, c.measured)
		}
		if c.measured > 0 && Fits(v, c.measured-1) == nil {
			t.Errorf("%s: taken for less than the %d bytes it takes", c.name, c.measured)
		}
	}
}

// JSON text is measured as the arrays it becomes, and refused when it nests
// deeper than PHP's parser goes.
func TestFitsJSON(t *testing.T) {
	text := []byte(`{"aa": 1,"bb":[1,2,3,4,5,6,7,8,9], "cc":"a,[{\"", "dd":{}, "ee":[]}`)
	// A map of five (56 + 320), its keys (5 of 32), a list of nine (376), a
	// string of six (32) and two empty arrays, which this counts and PHP
	// shares.
	const measured = 56 + 320 + 5*32 + 376 + 32
	v := AppendJSON(nil, text)
	if err := Fits(v, measured*5/4+2*phpArray); err != nil {
		t.Errorf("taken for more than a quarter over the %d bytes it takes", measured)
	}
	if Fits(v, measured-1) == nil {
		t.Errorf("taken for less than the %d bytes it takes", measured)
	}
	nested := func(n int) []byte {
		return AppendJSON(nil, append(bytes.Repeat([]byte(`{"a":[`), n/2), bytes.Repeat([]byte(`]}`), n/2)...))
	}
	if err := Fits(nested(JSONDepth), 1<<30); err != nil {
		t.Errorf("%d levels, which PHP decodes: %v", JSONDepth, err)
	}
	if err := Fits(nested(JSONDepth+2), 1<<30); !errors.Is(err, ErrTooDeep) {
		t.Errorf("%d levels: %v, want ErrTooDeep", JSONDepth+2, err)
	}
}

// No byte of a value takes more than Densest of PHP's memory, so that a
// short value needs no look.
func TestDensest(t *testing.T) {
	deep := func(open []byte) []byte {
		return append(bytes.Repeat(open, MaxDepth), TagNull)
	}
	for name, v := range map[string][]byte{
		"lists in lists":  deep(AppendList(nil, 1)),
		"maps in maps":    deep(AppendKey(AppendMap(nil, 1), "")),
		"a list of maps":  append(AppendList(nil, 1000), bytes.Repeat(AppendMap(nil, 0), 1000)...),
		"a list of twos":  append(AppendList(nil, 1000), bytes.Repeat(AppendString(nil, "ab"), 1000)...),
		"a map of nulls":  Encode(map[string]any{"": nil}),
		"a list of nulls": Encode([]any{nil}),
	} {
		if err := Fits(v, len(v)*Densest); err != nil {
			t.Errorf("%s: %d bytes take more than %d times that: %v", name, len(v), Densest, err)
		}
	}
}

// JSON text that is too short to nest deeper than PHP decodes is also far
// from large, whatever it holds: such text needs no look either.
func TestShortJSONIsSmall(t *testing.T) {
	for name, open := range map[string]string{"lists": "[", "maps": `{"":`, "empty lists": "[],", "strings": `"",`} {
		text := bytes.Repeat([]byte(open), JSONDepth/len(open))
		if err := Fits(AppendJSON(nil, text), 1<<20); err != nil {
			t.Errorf("%d bytes of %s: %v", len(text), name, err)
		}
	}
}

func TestFitsRefusesWhatCWould(t *testing.T) {
	for name, v := range map[string][]byte{
		"cut short":      AppendList(nil, 2),
		"bytes left":     append(AppendNull(nil), TagNull),
		"an unknown tag": {99},
	} {
		if Fits(v, 1<<30) == nil {
			t.Errorf("%s: fits", name)
		}
	}
}

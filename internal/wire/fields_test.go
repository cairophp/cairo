package wire

import (
	"reflect"
	"testing"
)

func TestFields(t *testing.T) {
	type inner struct {
		Deep  int `json:"deep"`
		Named int `json:"named"` // hidden by the outer field of that key
	}
	type outer struct {
		Plain  string
		Named  float64 `json:"named"`
		Empty  *int    `json:"empty,omitempty"`
		Zero   bool    `json:",omitzero"`
		Hidden string  `json:"-"`
		Twice  int     `json:"Plain"` // the second field of a key does not count
		lower  int
		inner
	}
	_ = outer{}.lower
	got := Fields(reflect.TypeFor[outer]())
	want := []struct {
		key  string
		kind reflect.Kind
		omit bool
	}{{"Plain", reflect.String, false}, {"named", reflect.Float64, false}, {"empty", reflect.Pointer, true}, {"Zero", reflect.Bool, true}, {"deep", reflect.Int, false}}
	if len(got) != len(want) {
		t.Fatalf("got %d fields: %+v", len(got), got)
	}
	for i, w := range want {
		if got[i].Key != w.key || got[i].Type.Kind() != w.kind || got[i].Omit != w.omit {
			t.Errorf("field %d: got %+v, want %+v", i, got[i], w)
		}
	}
	if v := reflect.ValueOf(outer{inner: inner{Deep: 7}}).FieldByIndex(got[4].Index); v.Int() != 7 {
		t.Errorf("the index of an embedded struct's field leads to %v", v)
	}
}

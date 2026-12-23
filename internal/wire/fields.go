package wire

import (
	"reflect"
	"strings"
)

// Field is one field of a struct as the keys of a map fill it.
type Field struct {
	Key   string // its `json` name, or the field's own
	Type  reflect.Type
	Index []int // where it is, for reflect.Value.FieldByIndex
	// Omit is whether its tag says omitempty or omitzero: a value that the
	// one who writes the struct may leave out.
	Omit bool
}

// Fields returns the fields of struct type t that a map's keys fill, in
// the struct's order, those of an embedded struct included. Of two fields
// with one key the first counts.
func Fields(t reflect.Type) []Field {
	var fields []Field
	taken := map[string]bool{}
	for _, f := range reflect.VisibleFields(t) {
		if !f.IsExported() || f.Anonymous {
			continue
		}
		key, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if key == "-" {
			continue
		}
		if key == "" {
			key = f.Name
		}
		if taken[key] {
			continue
		}
		taken[key] = true
		omit := false
		for _, o := range strings.Split(opts, ",") {
			omit = omit || o == "omitempty" || o == "omitzero"
		}
		fields = append(fields, Field{Key: key, Type: f.Type, Index: f.Index, Omit: omit})
	}
	return fields
}

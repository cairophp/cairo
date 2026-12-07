package cairo

import (
	"encoding"
	"encoding/json"
	"math"
	"math/bits"
	"reflect"
	"strings"
	"sync"

	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/wire"
)

// A function is a PHP function of its own as well (geo.distance is
// Native\Geo\distance()), and the fields of its argument are that
// function's parameters, by their `json` names and in the struct's order:
//
//	type Points struct {
//		From Point `json:"from"`
//		To   Point `json:"to"`
//	}
//
//	$km = \Native\Geo\distance(from: $a, to: $b);
//
// The fields at the end of the struct that are pointers or tagged
// omitempty may be left out. An argument that is no struct, or has a field
// whose name PHP cannot have for a parameter, is the function's one
// parameter, an array, as Cairo\Native::call() takes it.

// describe says what f's own PHP function takes and returns.
func describe(f *funcs.Func, in, out reflect.Type) {
	f.Params = paramsOf(in)
	f.Result, f.ResultNull, f.ResultDoc = phpType(out, 0, true)
}

// paramsOf is the parameters for an argument of type in: nil when it
// takes the one array.
func paramsOf(in reflect.Type) []funcs.Param {
	if in.Kind() != reflect.Struct {
		return nil
	}
	fields := wire.Fields(in)
	if len(fields) > funcs.MaxParams {
		return nil
	}
	params := make([]funcs.Param, len(fields))
	for i, field := range fields {
		if !phpIdentifier(field.Key) {
			return nil
		}
		kind, null, doc := phpType(field.Type, 0, false)
		params[i] = funcs.Param{Name: field.Key, Kind: kind, Null: null, Doc: doc}
	}
	for i := len(fields) - 1; i >= 0 && (fields[i].Omit || fields[i].Type.Kind() == reflect.Pointer); i-- {
		params[i].Optional = true
	}
	return params
}

// phpIdentifier is whether PHP can have name for a parameter. Plain ASCII
// only: it becomes part of a function's signature.
func phpIdentifier(name string) bool {
	if name == "" || len(name) > funcs.MaxName || name == "this" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
		if !letter && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// docDepth is how far into a type its fields are spelled out for PHP's tools.
const docDepth = 3

// phpType is what PHP has for a value of type t: its kind, whether null
// stands for one too, and the type as PHP's tools write it. result is for
// a value that Go writes: a nil pointer is written there, as null, where
// an argument may leave the key out.
func phpType(t reflect.Type, depth int, result bool) (funcs.Kind, bool, string) {
	if t == reflect.TypeFor[wire.Raw]() || t == reflect.TypeFor[json.RawMessage]() {
		return funcs.Mixed, true, "mixed"
	}
	if result && t.Kind() != reflect.Interface && (writesItself(t) || t.Kind() != reflect.Pointer && writesItself(reflect.PointerTo(t))) {
		return funcs.Mixed, true, "mixed" // whatever its method writes
	}
	switch t.Kind() {
	case reflect.Bool:
		return funcs.Bool, false, "bool"
	case reflect.Uint, reflect.Uint64, reflect.Uintptr:
		if result {
			return funcs.Mixed, false, "int|float" // a float past PHP's largest int
		}
		return funcs.Int, false, "int"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint8, reflect.Uint16, reflect.Uint32:
		return funcs.Int, false, "int"
	case reflect.Float32, reflect.Float64:
		return funcs.Float, false, "float"
	case reflect.String:
		return funcs.String, false, "string"
	case reflect.Pointer:
		kind, _, doc := phpType(t.Elem(), depth, result)
		if doc != "mixed" {
			doc += "|null"
		}
		return kind, true, doc
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return funcs.String, t.Kind() == reflect.Slice, "string"
		}
		// Go writes a nil list or map as PHP's empty array.
		_, _, elem := phpType(t.Elem(), depth+1, result)
		return funcs.Array, !result && t.Kind() == reflect.Slice, "list<" + elem + ">"
	case reflect.Map:
		_, _, elem := phpType(t.Elem(), depth+1, result)
		return funcs.Array, !result, "array<string, " + elem + ">"
	case reflect.Struct:
		return funcs.Array, false, shape(t, depth, result)
	}
	return funcs.Mixed, true, "mixed"
}

// writesItself is whether values of type t are written by a method of
// theirs (internal/wire's encoder): as any value at all.
func writesItself(t reflect.Type) bool {
	return t.Implements(reflect.TypeFor[json.Marshaler]()) || t.Implements(reflect.TypeFor[encoding.TextMarshaler]())
}

// shape is a struct as the array PHP has for it: array{lat: float, lng: float}.
func shape(t reflect.Type, depth int, result bool) string {
	fields := wire.Fields(t)
	if depth >= docDepth || len(fields) == 0 {
		return "array<string, mixed>"
	}
	var b strings.Builder
	b.WriteString("array{")
	for i, field := range fields {
		if !phpIdentifier(field.Key) {
			return "array<string, mixed>"
		}
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(field.Key)
		if field.Omit || !result && field.Type.Kind() == reflect.Pointer {
			b.WriteByte('?')
		}
		_, _, doc := phpType(field.Type, depth+1, result)
		b.WriteString(": " + doc)
	}
	return b.String() + "}"
}

// slotted is whether a value of type t crosses as eight bytes that need no
// check: what PHP has for it fits whatever it holds.
func slotted(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.Int64, reflect.Float64:
		return true
	case reflect.Int:
		return bits.UintSize == 64
	}
	return false
}

// slots is the memory of one call with numbers alone: the two values, and
// where each parameter and the result are in them, found once for the
// frame so that a call asks reflect for nothing but to set and to read.
type slots[In, Out any] struct {
	in     In
	out    Out
	fields []reflect.Value
	result reflect.Value
}

// scalars is the call of a quick function whose parameters and result are
// numbers alone (funcs.Scalars), or nil when it is none: nothing is packed
// for such a call and nothing unpacked.
func scalars[In, Out any](fn func(In) (Out, error)) funcs.Scalars {
	in, out := reflect.TypeFor[In](), reflect.TypeFor[Out]()
	if in.Kind() != reflect.Struct || !slotted(out) {
		return nil
	}
	fields := wire.Fields(in)
	if len(fields) > funcs.MaxSlots || paramsOf(in) == nil {
		return nil
	}
	for _, field := range fields {
		// A field of an embedded struct may be behind a pointer.
		if !slotted(field.Type) || len(field.Index) != 1 {
			return nil
		}
	}
	frames := sync.Pool{New: func() any {
		f := new(slots[In, Out])
		arg := reflect.ValueOf(&f.in).Elem()
		for _, field := range fields {
			f.fields = append(f.fields, arg.FieldByIndex(field.Index))
		}
		f.result = reflect.ValueOf(&f.out).Elem()
		return f
	}}
	return func(values []uint64) (uint64, *funcs.Failure) {
		if len(values) < len(fields) {
			return 0, &funcs.Failure{Kind: funcs.Internal, Message: "cairo: a call with fewer values than the function has parameters"}
		}
		// A frame that fn panicked with is dropped, as in codec.call.
		f := frames.Get().(*slots[In, Out])
		for i, field := range f.fields {
			switch field.Kind() {
			case reflect.Bool:
				field.SetBool(values[i] != 0)
			case reflect.Float64:
				field.SetFloat(math.Float64frombits(values[i]))
			default:
				field.SetInt(int64(values[i]))
			}
		}
		var err error
		var res uint64
		if f.out, err = fn(f.in); err == nil {
			switch f.result.Kind() {
			case reflect.Bool:
				if f.result.Bool() {
					res = 1
				}
			case reflect.Float64:
				res = math.Float64bits(f.result.Float())
			default:
				res = uint64(f.result.Int())
			}
		}
		// Numbers alone: the next call sets every one of them, and
		// finds nothing of this call's in a field it does not set.
		var none In
		var zero Out
		f.in, f.out = none, zero
		frames.Put(f)
		if err != nil {
			return 0, failure(err)
		}
		return res, nil
	}
}

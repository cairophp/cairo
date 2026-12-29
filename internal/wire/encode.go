package wire

import (
	"encoding"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Marshal encodes v, the mirror of Unmarshal: what a Go function returns to
// PHP, written in wire's form with no JSON text in between.
//
// It reads a struct as encoding/json does, so that a result keeps its `json`
// tags (a name, "-", omitempty, omitzero), and writes a map's keys in order.
// What differs is what PHP is better served by: a []byte is a binary-safe
// string, a nil slice or map is PHP's empty array and not null, an integer
// stays an integer and a float a float, and an unsigned integer beyond
// int64 goes as a float, as json_decode() would read it. A type with its
// own MarshalJSON goes as its JSON text and one with MarshalText as that
// string. A value that nests deeper than MaxDepth, which is all the decoder
// in C takes, or that has no form in PHP (a channel, a function) is an
// error.
func Marshal(v any) ([]byte, error) {
	return AppendMarshal(nil, v)
}

// AppendMarshal appends what Marshal returns for v to b.
func AppendMarshal(b []byte, v any) ([]byte, error) {
	if v == nil {
		return AppendNull(b), nil
	}
	return encoderOf(reflect.TypeOf(v))(b, reflect.ValueOf(v), 0)
}

// encoder appends a value of the type it was made for. What a type needs
// is found once: a result of fifty structs measured 4.5 µs with a look at
// each value's type and 2.1 µs with an encoder for the type.
type encoder func(b []byte, v reflect.Value, depth int) ([]byte, error)

var encoders sync.Map // reflect.Type -> encoder

func encoderOf(t reflect.Type) encoder {
	if e, ok := encoders.Load(t); ok {
		return e.(encoder)
	}
	// A type that contains itself finds this stand-in while its encoder is
	// being made, and so does another goroutine, which waits for it.
	var made sync.WaitGroup
	var e encoder
	made.Add(1)
	if other, loaded := encoders.LoadOrStore(t, encoder(func(b []byte, v reflect.Value, depth int) ([]byte, error) {
		made.Wait()
		return e(b, v, depth)
	})); loaded {
		return other.(encoder)
	}
	e = newEncoder(t)
	made.Done()
	encoders.Store(t, e)
	return e
}

var (
	jsonMarshaler = reflect.TypeFor[json.Marshaler]()
	textMarshaler = reflect.TypeFor[encoding.TextMarshaler]()
)

var errDeep = errors.New("wire: nested too deep")

// writesItself is whether a type has a method that says how it is written.
func writesItself(t reflect.Type) bool {
	return t.Implements(jsonMarshaler) || t.Implements(textMarshaler)
}

func newEncoder(t reflect.Type) encoder {
	if t.Kind() != reflect.Interface && writesItself(t) {
		return byMethod
	}
	plain := plainEncoder(t)
	if t.Kind() != reflect.Interface && t.Kind() != reflect.Pointer && writesItself(reflect.PointerTo(t)) {
		// A method on the pointer counts where the value has an address, as
		// it does for encoding/json.
		return func(b []byte, v reflect.Value, depth int) ([]byte, error) {
			if v.CanAddr() {
				return byMethod(b, v.Addr(), depth)
			}
			return plain(b, v, depth)
		}
	}
	return plain
}

// byMethod appends a value whose type says itself how it is written.
func byMethod(b []byte, v reflect.Value, _ int) ([]byte, error) {
	if v.Kind() == reflect.Pointer && v.IsNil() {
		return AppendNull(b), nil
	}
	if m, isJSON := v.Interface().(json.Marshaler); isJSON {
		raw, err := m.MarshalJSON()
		if err != nil {
			return b, err
		}
		return AppendJSON(b, raw), nil
	}
	text, err := v.Interface().(encoding.TextMarshaler).MarshalText()
	if err != nil {
		return b, err
	}
	return AppendBytes(b, text), nil
}

func plainEncoder(t reflect.Type) encoder {
	switch t.Kind() {
	case reflect.Bool:
		return func(b []byte, v reflect.Value, _ int) ([]byte, error) { return AppendBool(b, v.Bool()), nil }
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return func(b []byte, v reflect.Value, _ int) ([]byte, error) { return AppendInt(b, v.Int()), nil }
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return func(b []byte, v reflect.Value, _ int) ([]byte, error) {
			if u := v.Uint(); u > math.MaxInt64 {
				return AppendFloat(b, float64(u)), nil
			}
			return AppendInt(b, int64(v.Uint())), nil
		}
	case reflect.Float32, reflect.Float64:
		return func(b []byte, v reflect.Value, _ int) ([]byte, error) { return AppendFloat(b, v.Float()), nil }
	case reflect.String:
		return func(b []byte, v reflect.Value, _ int) ([]byte, error) {
			if uint64(v.Len()) > math.MaxUint32 {
				return b, errTooLong
			}
			return AppendString(b, v.String()), nil
		}
	case reflect.Interface:
		return func(b []byte, v reflect.Value, depth int) ([]byte, error) {
			if v.IsNil() {
				return AppendNull(b), nil
			}
			return encoderOf(v.Elem().Type())(b, v.Elem(), depth)
		}
	case reflect.Pointer:
		elem := encoderOf(t.Elem())
		// A pointer to an interface or a pointer is how a value can hold
		// itself (x = &x): such a level counts, so a cycle ends at MaxDepth
		// and not with the stack.
		step := 0
		if k := t.Elem().Kind(); k == reflect.Interface || k == reflect.Pointer {
			step = 1
		}
		return func(b []byte, v reflect.Value, depth int) ([]byte, error) {
			if v.IsNil() {
				return AppendNull(b), nil
			}
			if depth+step > MaxDepth {
				return b, errDeep
			}
			return elem(b, v.Elem(), depth+step)
		}
	case reflect.Slice:
		return sliceEncoder(t)
	case reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			// A string to PHP, as a slice of bytes is (phpType).
			return func(b []byte, v reflect.Value, _ int) ([]byte, error) {
				s := make([]byte, v.Len())
				reflect.Copy(reflect.ValueOf(s), v)
				return AppendBytes(b, s), nil
			}
		}
		return listEncoder(t)
	case reflect.Map:
		return mapEncoder(t)
	case reflect.Struct:
		return structEncoder(t)
	}
	return func(b []byte, _ reflect.Value, _ int) ([]byte, error) {
		return b, fmt.Errorf("wire: a %s has no form in PHP", t)
	}
}

func sliceEncoder(t reflect.Type) encoder {
	switch {
	case t == rawValue:
		return func(b []byte, v reflect.Value, _ int) ([]byte, error) {
			if v.Len() == 0 {
				return AppendNull(b), nil
			}
			return append(b, v.Bytes()...), nil
		}
	case t.Elem().Kind() == reflect.Uint8:
		return func(b []byte, v reflect.Value, _ int) ([]byte, error) {
			if uint64(v.Len()) > math.MaxUint32 {
				return b, errTooLong
			}
			if v.IsNil() {
				return AppendNull(b), nil // the nil that Unmarshal makes of null
			}
			return AppendBytes(b, v.Bytes()), nil
		}
	}
	return listEncoder(t)
}

func listEncoder(t reflect.Type) encoder {
	elem := encoderOf(t.Elem())
	return func(b []byte, v reflect.Value, depth int) ([]byte, error) {
		if depth >= MaxDepth {
			return b, errDeep
		}
		n := v.Len()
		b = AppendList(b, n)
		var err error
		for i := 0; i < n; i++ {
			if b, err = elem(b, v.Index(i), depth+1); err != nil {
				return b, err
			}
		}
		return b, nil
	}
}

func mapEncoder(t reflect.Type) encoder {
	key := keyWriter(t.Key())
	if key == nil {
		return func(b []byte, _ reflect.Value, _ int) ([]byte, error) {
			return b, fmt.Errorf("wire: a map keyed by %s has no form in PHP", t.Key())
		}
	}
	elem := encoderOf(t.Elem())
	type entry struct {
		key   string
		value reflect.Value
	}
	return func(b []byte, v reflect.Value, depth int) ([]byte, error) {
		if depth >= MaxDepth {
			return b, errDeep
		}
		if v.Len() == 0 {
			return AppendList(b, 0), nil // PHP has one empty array
		}
		entries := make([]entry, 0, v.Len())
		for it := v.MapRange(); it.Next(); {
			entries = append(entries, entry{key(it.Key()), it.Value()})
		}
		slices.SortFunc(entries, func(x, y entry) int { return strings.Compare(x.key, y.key) })
		b = AppendMap(b, len(entries))
		var err error
		for _, e := range entries {
			if b, err = elem(AppendKey(b, e.key), e.value, depth+1); err != nil {
				return b, err
			}
		}
		return b, nil
	}
}

// keyWriter is how a map's key becomes what PHP has for it: a string, or an
// integer in digits. Nil for a type that is neither.
func keyWriter(t reflect.Type) func(reflect.Value) string {
	switch t.Kind() {
	case reflect.String:
		return reflect.Value.String
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return func(k reflect.Value) string { return strconv.FormatInt(k.Int(), 10) }
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return func(k reflect.Value) string { return strconv.FormatUint(k.Uint(), 10) }
	}
	return nil
}

// writtenField is a struct's field as Marshal writes it.
type writtenField struct {
	key       []byte // as AppendKey writes the name
	index     []int
	encode    encoder
	omitEmpty bool
	omitZero  bool
}

func structEncoder(t reflect.Type) encoder {
	fields := writtenFields(t)
	return func(b []byte, v reflect.Value, depth int) ([]byte, error) {
		if depth >= MaxDepth {
			return b, errDeep
		}
		at := len(b)
		b = AppendMap(b, 0)
		n := 0
		var err error
		for i := range fields {
			f := &fields[i]
			fv, ok := fieldOf(v, f.index)
			if !ok || f.omitEmpty && isEmpty(fv) || f.omitZero && fv.IsZero() {
				continue
			}
			if b, err = f.encode(append(b, f.key...), fv, depth+1); err != nil {
				return b, err
			}
			n++
		}
		binary.LittleEndian.PutUint32(b[at+1:], uint32(n))
		return b, nil
	}
}

// writtenFields is the fields of a struct type in the order they are
// declared, under the names that planOf reads them by.
func writtenFields(t reflect.Type) []writtenField {
	var fields []writtenField
	seen := map[string]bool{}
	for _, f := range reflect.VisibleFields(t) {
		if !f.IsExported() || f.Anonymous {
			continue
		}
		name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		w := writtenField{key: AppendKey(nil, name), index: f.Index, encode: encoderOf(f.Type)}
		for _, o := range strings.Split(options, ",") {
			w.omitEmpty = w.omitEmpty || o == "omitempty"
			w.omitZero = w.omitZero || o == "omitzero"
		}
		fields = append(fields, w)
	}
	return fields
}

// fieldOf is the field of v at index, the path that reflect.VisibleFields
// gives: ok is false when the path goes through an embedded pointer that
// is nil, a field that encoding/json leaves out too.
func fieldOf(v reflect.Value, index []int) (reflect.Value, bool) {
	if len(index) == 1 {
		return v.Field(index[0]), true
	}
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return v, false
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return v, true
}

// isEmpty is what omitempty leaves out, as encoding/json has it.
func isEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Interface, reflect.Pointer:
		return v.IsZero()
	}
	return false
}

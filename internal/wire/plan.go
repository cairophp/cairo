package wire

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"reflect"
	"strings"
	"sync"
)

// decoder reads one value into v, which is of the type the decoder was
// made for, and says where the value ended. What a type needs is found
// once, as for the encoder: four floats into a struct measured 140 ns with
// a look at each value's type and each key in the type's table, and 80 ns
// with a decoder for the type.
//
// A decoder has a short way for the value its type most often gets (a
// float for a float64, a map with the keys in the struct's order for a
// struct) and hands everything else to the reader's own value(), which
// knows every case: so the two never differ, which FuzzDecoders holds
// them to.
//
// The reader comes by value and its place goes back: a pointer that is
// passed to a function found in a table is allocated, and this way the
// reader of a call stays on its stack.
type decoder func(r reader, v reflect.Value, depth int) (int, error)

// walk is the decoder that every type has: the reader's value().
func walk(r reader, v reflect.Value, depth int) (int, error) {
	err := r.value(v, depth)
	return r.i, err
}

var decoders sync.Map // reflect.Type -> decoder

func decoderOf(t reflect.Type) decoder {
	if d, ok := decoders.Load(t); ok {
		return d.(decoder)
	}
	// A type that contains itself finds this stand-in while its decoder is
	// being made, and so does another goroutine, which waits for it.
	var made sync.WaitGroup
	var d decoder
	made.Add(1)
	if other, loaded := decoders.LoadOrStore(t, decoder(func(r reader, v reflect.Value, depth int) (int, error) {
		made.Wait()
		return d(r, v, depth)
	})); loaded {
		return other.(decoder)
	}
	d = newDecoder(t)
	made.Done()
	decoders.Store(t, d)
	return d
}

func newDecoder(t reflect.Type) decoder {
	if t == rawValue || t == rawMessage {
		return walk
	}
	switch t.Kind() {
	case reflect.Bool:
		return decodeBool
	case reflect.Int64:
		return decodeInt
	case reflect.Int:
		if bits.UintSize == 64 {
			return decodeInt
		}
	case reflect.Float32, reflect.Float64:
		return decodeFloat
	case reflect.String:
		return decodeString
	case reflect.Pointer:
		return pointerDecoder(t)
	case reflect.Slice:
		if t.Elem().Kind() != reflect.Uint8 {
			return sliceDecoder(t)
		}
	case reflect.Map:
		if t.Key().Kind() == reflect.String {
			return mapDecoder(t)
		}
	case reflect.Struct:
		return structDecoder(t)
	}
	return walk
}

func decodeBool(r reader, v reflect.Value, depth int) (int, error) {
	if r.i < len(r.b) && (r.b[r.i] == TagTrue || r.b[r.i] == TagFalse) {
		v.SetBool(r.b[r.i] == TagTrue)
		return r.i + 1, nil
	}
	return walk(r, v, depth)
}

// decodeInt is for an integer of 64 bits, which every integer of PHP's fits.
func decodeInt(r reader, v reflect.Value, depth int) (int, error) {
	if len(r.b)-r.i >= 9 && r.b[r.i] == TagInt {
		v.SetInt(int64(binary.LittleEndian.Uint64(r.b[r.i+1:])))
		return r.i + 9, nil
	}
	return walk(r, v, depth)
}

func decodeFloat(r reader, v reflect.Value, depth int) (int, error) {
	if len(r.b)-r.i >= 9 && r.b[r.i] == TagFloat {
		v.SetFloat(math.Float64frombits(binary.LittleEndian.Uint64(r.b[r.i+1:])))
		return r.i + 9, nil
	}
	return walk(r, v, depth)
}

func decodeString(r reader, v reflect.Value, depth int) (int, error) {
	if r.i < len(r.b) && r.b[r.i] == TagString {
		r.i++
		s, err := r.bytes()
		if err != nil {
			return r.i, err
		}
		v.SetString(string(s))
		return r.i, nil
	}
	return walk(r, v, depth)
}

func pointerDecoder(t reflect.Type) decoder {
	elem := decoderOf(t.Elem())
	return func(r reader, v reflect.Value, depth int) (int, error) {
		if r.i < len(r.b) && r.b[r.i] == TagNull {
			v.SetZero()
			return r.i + 1, nil
		}
		if v.IsNil() {
			v.Set(reflect.New(t.Elem()))
		}
		return elem(r, v.Elem(), depth)
	}
}

func sliceDecoder(t reflect.Type) decoder {
	elem := decoderOf(t.Elem())
	return func(r reader, v reflect.Value, depth int) (int, error) {
		if r.i >= len(r.b) || r.b[r.i] != TagList {
			return walk(r, v, depth)
		}
		r.i++
		n, err := r.count(depth)
		if err != nil {
			return r.i, err
		}
		v.Set(reflect.MakeSlice(t, n, n))
		for i := 0; i < n; i++ {
			if r.i, err = elem(r, v.Index(i), depth+1); err != nil {
				return r.i, err
			}
		}
		return r.i, nil
	}
}

func mapDecoder(t reflect.Type) decoder {
	elem := decoderOf(t.Elem())
	return func(r reader, v reflect.Value, depth int) (int, error) {
		if r.i >= len(r.b) || r.b[r.i] != TagMap {
			return walk(r, v, depth)
		}
		r.i++
		n, err := r.count(depth)
		if err != nil {
			return r.i, err
		}
		v.Set(reflect.MakeMapWithSize(t, n))
		value := reflect.New(t.Elem()).Elem()
		for i := 0; i < n; i++ {
			key, err := r.bytes()
			if err != nil {
				return r.i, err
			}
			value.SetZero()
			if r.i, err = elem(r, value, depth+1); err != nil {
				return r.i, err
			}
			v.SetMapIndex(reflect.ValueOf(string(key)).Convert(t.Key()), value)
		}
		return r.i, nil
	}
}

// structPlan is how the keys of a map fill a struct type: its fields in
// the struct's order, those of an embedded struct included, each with the
// key of its `json` name and the decoder of its type.
type structPlan struct {
	fields []planField
	at     map[string]int // a key to its field
}

type planField struct {
	key   string
	index []int
	dec   decoder
}

var structPlans sync.Map // reflect.Type -> *structPlan

func planOf(t reflect.Type) *structPlan {
	if p, ok := structPlans.Load(t); ok {
		return p.(*structPlan)
	}
	p := &structPlan{at: map[string]int{}}
	for _, f := range Fields(t) {
		p.at[f.Key] = len(p.fields)
		p.fields = append(p.fields, planField{key: f.Key, index: f.Index, dec: decoderOf(f.Type)})
	}
	structPlans.Store(t, p)
	return p
}

func structDecoder(t reflect.Type) decoder {
	plan := planOf(t)
	return func(r reader, v reflect.Value, depth int) (int, error) {
		if r.i >= len(r.b) || r.b[r.i] != TagMap {
			return walk(r, v, depth)
		}
		r.i++
		n, err := r.count(depth)
		if err == nil {
			err = plan.fill(&r, v, n, depth)
		}
		return r.i, err
	}
}

// fill reads the n entries of a map into the struct v. A caller most often
// writes the keys in the struct's order, so the field after the last one
// is asked first, and a key is looked up only when it is another's.
func (p *structPlan) fill(r *reader, v reflect.Value, n, depth int) error {
	next := 0
	for i := 0; i < n; i++ {
		key, err := r.bytes()
		if err != nil {
			return err
		}
		here := next
		if here >= len(p.fields) || string(key) != p.fields[here].key {
			if here = p.find(key); here < 0 {
				if err := r.skip(depth + 1); err != nil {
					return err
				}
				continue
			}
		}
		f := &p.fields[here]
		next = here + 1
		field := v
		if len(f.index) == 1 {
			field = v.Field(f.index[0])
		} else if field, err = fieldAt(v, f.index); err != nil {
			return err
		}
		if r.i, err = f.dec(*r, field, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// find is where the field with key is: as it is and then, as encoding/json
// does, without regard to case. -1 when no field has it.
func (p *structPlan) find(key []byte) int {
	if i, ok := p.at[string(key)]; ok {
		return i
	}
	for i := range p.fields {
		if strings.EqualFold(p.fields[i].key, string(key)) {
			return i
		}
	}
	return -1
}

// fieldAt is the field of v at index, through the embedded pointers on
// the way, which are made where they are nil, as encoding/json does. One
// that cannot be set (an unexported embedded pointer) is an error, not
// reflect's panic.
func fieldAt(v reflect.Value, index []int) (reflect.Value, error) {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				if !v.CanSet() {
					return reflect.Value{}, fmt.Errorf("wire: a field behind the unexported embedded %s", v.Type())
				}
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return v, nil
}

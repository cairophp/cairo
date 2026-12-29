package wire

import (
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"unsafe"
)

// shape is how a value of a type is in memory, for the types that are read
// and written there directly. Everything else is reflect's.
type shape uint8

const (
	shapeOther shape = iota
	shapeBool
	shapeInt // 64 bits, which every integer of PHP's fits
	shapeFloat
	shapeFloat32
	shapeString
	shapePointer
	shapeList // a slice, but not of bytes
	shapeMap  // keyed by a string
	shapeStruct
)

func shapeOf(t reflect.Type) shape {
	switch t.Kind() {
	case reflect.Bool:
		return shapeBool
	case reflect.Int, reflect.Int64:
		if t.Size() == 8 {
			return shapeInt
		}
	case reflect.Float64:
		return shapeFloat
	case reflect.Float32:
		return shapeFloat32
	case reflect.String:
		return shapeString
	case reflect.Pointer:
		return shapePointer
	case reflect.Slice:
		if t.Elem().Kind() != reflect.Uint8 {
			return shapeList
		}
	case reflect.Map:
		if t.Key().Kind() == reflect.String {
			return shapeMap
		}
	case reflect.Struct:
		return shapeStruct
	}
	return shapeOther
}

// plan is how a value of one type is read: found once for the type, with
// where each field of a struct is in its memory. A field that is written at
// its offset costs a third less than one that is found and set through a
// reflect.Value (a call with an order of nine lines 3.4 to 2.8 µs).
//
// This is unsafe code, and what makes it right is all here: a plan is only
// given a pointer to a value of its own type (Unmarshal's argument, an
// element of a slice that reflect made, a field at the offset that reflect
// names), and each case of read() writes the type that its shape stands for.
//
// A plan has a short way for the value its type most often gets (a float
// for a float64, a map with the keys in the struct's order for a struct)
// and hands everything else to the reader's own value(), which knows every
// case: so the two never differ, which FuzzDecoders holds them to.
type plan struct {
	shape  shape
	typ    reflect.Type
	elem   *plan // of a pointer, a list or a map
	size   uintptr
	fields []planField
	at     map[string]int // a struct's key to its field
}

// planField is one key of a struct: those of an embedded struct are its
// own, in the struct's order.
type planField struct {
	key    string
	plan   *plan
	offset uintptr
	behind []int // the path to a field behind an embedded pointer, which has no offset
}

var (
	plans    sync.Map // reflect.Type -> *plan, complete: nobody writes to one that is here
	planning sync.Mutex
)

func planOf(t reflect.Type) *plan {
	if p, ok := plans.Load(t); ok {
		return p.(*plan)
	}
	planning.Lock()
	defer planning.Unlock()
	// Kept apart until all of them are complete: a type that contains
	// itself finds its own here.
	made := map[reflect.Type]*plan{}
	p := newPlan(t, made)
	for t, p := range made {
		plans.Store(t, p)
	}
	return p
}

func newPlan(t reflect.Type, made map[reflect.Type]*plan) *plan {
	if p, ok := plans.Load(t); ok {
		return p.(*plan)
	}
	if p, ok := made[t]; ok {
		return p
	}
	p := &plan{shape: shapeOf(t), typ: t, size: t.Size()}
	made[t] = p
	switch p.shape {
	case shapePointer, shapeList, shapeMap:
		p.elem = newPlan(t.Elem(), made)
	case shapeStruct:
		p.at = map[string]int{}
		for _, f := range Fields(t) {
			field := planField{key: f.Key, plan: newPlan(f.Type, made)}
			var ok bool
			if field.offset, ok = offsetOf(t, f.Index); !ok {
				field.behind = f.Index
			}
			p.at[f.Key] = len(p.fields)
			p.fields = append(p.fields, field)
		}
	}
	return p
}

// offsetOf is where the field at index is in the memory of struct type t,
// or false for one that is behind an embedded pointer.
func offsetOf(t reflect.Type, index []int) (uintptr, bool) {
	var offset uintptr
	for _, x := range index {
		if t.Kind() != reflect.Struct {
			return 0, false
		}
		f := t.Field(x)
		offset += f.Offset
		t = f.Type
	}
	return offset, true
}

// read reads one value into v, which points to a value of the plan's type.
func (p *plan) read(r *reader, v unsafe.Pointer, depth int) error {
	if r.i >= len(r.b) {
		return errCut
	}
	tag, rest := r.b[r.i], r.b[r.i+1:]
	switch p.shape {
	case shapeBool:
		if tag == TagTrue || tag == TagFalse {
			*(*bool)(v) = tag == TagTrue
			r.i++
			return nil
		}
	case shapeInt:
		if tag == TagInt && len(rest) >= 8 {
			*(*int64)(v) = int64(binary.LittleEndian.Uint64(rest))
			r.i += 9
			return nil
		}
	case shapeFloat:
		if tag == TagFloat && len(rest) >= 8 {
			*(*float64)(v) = math.Float64frombits(binary.LittleEndian.Uint64(rest))
			r.i += 9
			return nil
		}
	case shapeFloat32:
		if tag == TagFloat && len(rest) >= 8 {
			*(*float32)(v) = float32(math.Float64frombits(binary.LittleEndian.Uint64(rest)))
			r.i += 9
			return nil
		}
	case shapeString:
		if tag == TagString {
			r.i++
			s, err := r.bytes()
			if err != nil {
				return err
			}
			*(*string)(v) = string(s)
			return nil
		}
	case shapePointer:
		if tag != TagNull {
			to := (*unsafe.Pointer)(v)
			if *to == nil {
				*to = reflect.New(p.typ.Elem()).UnsafePointer()
			}
			return p.elem.read(r, *to, depth)
		}
	case shapeList:
		if tag == TagList {
			r.i++
			return p.readList(r, v, depth)
		}
	case shapeMap:
		if tag == TagMap {
			r.i++
			return p.readMap(r, v, depth)
		}
	case shapeStruct:
		if tag == TagMap {
			r.i++
			n, err := r.count(depth)
			if err != nil {
				return err
			}
			return p.fill(r, v, n, depth)
		}
	}
	return r.value(reflect.NewAt(p.typ, v).Elem(), depth)
}

func (p *plan) readList(r *reader, v unsafe.Pointer, depth int) error {
	n, err := r.count(depth)
	if err != nil {
		return err
	}
	list := reflect.MakeSlice(p.typ, n, n)
	reflect.NewAt(p.typ, v).Elem().Set(list)
	first := list.UnsafePointer()
	for i := range n {
		if err := p.elem.read(r, unsafe.Add(first, uintptr(i)*p.elem.size), depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (p *plan) size1() uintptr { return p.elem.size }

func (p *plan) readMap(r *reader, v unsafe.Pointer, depth int) error {
	n, err := r.count(depth)
	if err != nil {
		return err
	}
	m := reflect.MakeMapWithSize(p.typ, n)
	reflect.NewAt(p.typ, v).Elem().Set(m)
	value := reflect.New(p.typ.Elem())
	for range n {
		key, err := r.bytes()
		if err != nil {
			return err
		}
		value.Elem().SetZero()
		if err := p.elem.read(r, value.UnsafePointer(), depth+1); err != nil {
			return err
		}
		m.SetMapIndex(reflect.ValueOf(string(key)).Convert(p.typ.Key()), value.Elem())
	}
	return nil
}

// fill reads the n entries of a map into the struct v points to. A caller
// most often writes the keys in the struct's order, so the field after the
// last one is asked first, and a key is looked up only when it is another's.
func (p *plan) fill(r *reader, v unsafe.Pointer, n, depth int) error {
	next := 0
	for range n {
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
		at := unsafe.Add(v, f.offset)
		if f.behind != nil {
			field, err := fieldAt(reflect.NewAt(p.typ, v).Elem(), f.behind)
			if err != nil {
				return err
			}
			at = field.Addr().UnsafePointer()
		}
		if err := f.plan.read(r, at, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// find is where the field with key is: as it is and then, as encoding/json
// does, without regard to case. -1 when no field has it.
func (p *plan) find(key []byte) int {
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

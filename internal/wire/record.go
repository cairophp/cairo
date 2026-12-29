package wire

import (
	"math"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"unsafe"
)

// Records. A list of a hundred structs is the same names a hundred times,
// and in PHP making them cost most of what such a result did: each name is
// a string to make, to hash and to look for in the row. So the binary's C
// side has the names of each struct that a native function returns, as an
// array with the names and no values, and a struct crosses as the number of
// its record and its values: a row is a copy of that array with the values
// put in their places.
//
// Go numbers a struct type when a function that returns it is registered,
// and C takes the names once, as PHP starts (TakeRecords). A struct crosses
// as a map, as Marshal writes it, wherever that has not happened: in a
// process with no PHP, and for a type that came later.

const (
	// MaxRecordFields and MaxRecordKey bound what C keeps for a type.
	MaxRecordFields = 64
	MaxRecordKey    = 255
	// maxRecords is how many numbers a record has.
	maxRecords = 1 << 16
)

var (
	outlining sync.Mutex
	outlines  = map[reflect.Type]*outline{}
	records   [][]string // the keys of each record
	taken     atomic.Bool
)

// TakeRecords is the keys of every record, a record's number being its
// place, for the decoder that will read them: from now on they are written.
// The list is complete: a type that comes later has no number.
func TakeRecords() [][]string {
	outlining.Lock()
	defer outlining.Unlock()
	taken.Store(true)
	return records
}

// outline is how a value of one type is written: as plan is how it is read,
// with the same rule for what is unsafe in it. What has no short way (a map,
// a type that writes itself, a struct with omitempty) is the encoder's that
// Marshal has, so the two write the same but for the records.
type outline struct {
	shape  shape
	typ    reflect.Type
	elem   *outline // of a pointer or a list
	size   uintptr
	fields []outlineField
	record int     // a struct's number plus one, or 0 for one that crosses as a map
	write  encoder // for shapeOther
}

type outlineField struct {
	key     []byte // as AppendKey writes the name
	offset  uintptr
	outline *outline
}

func outlineOf(t reflect.Type) *outline {
	outlining.Lock()
	defer outlining.Unlock()
	return newOutline(t)
}

func newOutline(t reflect.Type) *outline {
	if o, ok := outlines[t]; ok {
		return o // or one that is being made, of a type that contains itself
	}
	o := &outline{shape: shapeOf(t), typ: t, size: t.Size(), write: encoderOf(t)}
	outlines[t] = o
	if writesItself(t) || writesItself(reflect.PointerTo(t)) {
		o.shape = shapeOther
		return o
	}
	switch o.shape {
	case shapeMap:
		o.shape = shapeOther
	case shapePointer:
		// A pointer to a pointer or an interface can hold itself, which
		// the encoder counts.
		if k := t.Elem().Kind(); k == reflect.Pointer || k == reflect.Interface {
			o.shape = shapeOther
			return o
		}
		o.elem = newOutline(t.Elem())
	case shapeList:
		o.elem = newOutline(t.Elem())
	case shapeStruct:
		if o.fields = outlineFields(t); o.fields == nil {
			o.shape = shapeOther
			return o
		}
		o.record = numberRecord(Fields(t))
	}
	return o
}

// outlineFields is the fields of a struct type that is always written with
// all of them, or nil for one that is not (omitempty, a field behind an
// embedded pointer, which can be nil) or has none.
func outlineFields(t reflect.Type) []outlineField {
	var fields []outlineField
	for _, f := range Fields(t) {
		offset, ok := offsetOf(t, f.Index)
		if !ok || f.Omit {
			return nil
		}
		fields = append(fields, outlineField{key: AppendKey(nil, f.Key), offset: offset, outline: newOutline(f.Type)})
	}
	return fields
}

// numberRecord gives a struct with these fields its record's number plus
// one, or 0 when it has none: C has the names already, there are too many of
// them, or PHP would have an integer for one ("7").
func numberRecord(fields []Field) int {
	if taken.Load() || len(records) == maxRecords || len(fields) > MaxRecordFields {
		return 0
	}
	keys := make([]string, len(fields))
	for i, f := range fields {
		if _, err := strconv.ParseInt(f.Key, 10, 64); err == nil || len(f.Key) > MaxRecordKey {
			return 0
		}
		keys[i] = f.Key
	}
	records = append(records, keys)
	return len(records)
}

// append appends the value v points to, which is of the outline's type.
func (o *outline) append(b []byte, v unsafe.Pointer, depth int) ([]byte, error) {
	switch o.shape {
	case shapeBool:
		return AppendBool(b, *(*bool)(v)), nil
	case shapeInt:
		return AppendInt(b, *(*int64)(v)), nil
	case shapeFloat:
		return AppendFloat(b, *(*float64)(v)), nil
	case shapeFloat32:
		return AppendFloat(b, float64(*(*float32)(v))), nil
	case shapeString:
		s := *(*string)(v)
		if uint64(len(s)) > math.MaxUint32 {
			return b, errTooLong
		}
		return AppendString(b, s), nil
	case shapePointer:
		to := *(*unsafe.Pointer)(v)
		if to == nil {
			return AppendNull(b), nil
		}
		return o.elem.append(b, to, depth)
	case shapeList:
		return o.appendList(b, v, depth)
	case shapeStruct:
		return o.appendStruct(b, v, depth)
	}
	return o.write(b, reflect.NewAt(o.typ, v).Elem(), depth)
}

func (o *outline) appendList(b []byte, v unsafe.Pointer, depth int) ([]byte, error) {
	if depth >= MaxDepth {
		return b, errDeep
	}
	// Every slice is the same three words: this one is read for its first
	// element's address and its length alone.
	list := *(*[]struct{})(v)
	first := unsafe.Pointer(unsafe.SliceData(list))
	b = AppendList(b, len(list))
	var err error
	for i := range list {
		if b, err = o.elem.append(b, unsafe.Add(first, uintptr(i)*o.elem.size), depth+1); err != nil {
			return b, err
		}
	}
	return b, nil
}

func (o *outline) appendStruct(b []byte, v unsafe.Pointer, depth int) ([]byte, error) {
	if depth >= MaxDepth {
		return b, errDeep
	}
	asRecord := o.record > 0 && taken.Load()
	if asRecord {
		b = append(b, TagRecord, byte(o.record-1), byte((o.record-1)>>8))
	} else {
		b = AppendMap(b, len(o.fields))
	}
	var err error
	for i := range o.fields {
		f := &o.fields[i]
		if !asRecord {
			b = append(b, f.key...)
		}
		if b, err = f.outline.append(b, unsafe.Add(v, f.offset), depth+1); err != nil {
			return b, err
		}
	}
	return b, nil
}

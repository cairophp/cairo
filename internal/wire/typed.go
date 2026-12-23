package wire

import "reflect"

// Decoder reads values of one type as Unmarshal does, with the type's
// decoder found once: a function that is called by name keeps one for its
// argument, so a call asks no table for it.
type Decoder[T any] struct{ read decoder }

// DecoderOf is the decoder of T.
func DecoderOf[T any]() Decoder[T] {
	return Decoder[T]{decoderOf(reflect.TypeFor[T]())}
}

// Unmarshal reads data into v, as Unmarshal(data, v) does.
func (d Decoder[T]) Unmarshal(data []byte, v *T) error {
	return read(d.read, data, reflect.ValueOf(v).Elem())
}

// Encoder writes values of one type as Marshal does, with the type's
// encoder found once.
type Encoder[T any] struct {
	write  encoder
	copied bool
}

// EncoderOf is the encoder of T.
func EncoderOf[T any]() Encoder[T] {
	t := reflect.TypeFor[T]()
	return Encoder[T]{encoderOf(t), addressCounts(t)}
}

// Append appends *v to b, as AppendMarshal(b, *v) does. The value is read
// where it is, which saves the copy that an interface makes of it.
func (e Encoder[T]) Append(b []byte, v *T) ([]byte, error) {
	if e.copied {
		return AppendMarshal(b, *v)
	}
	return e.write(b, reflect.ValueOf(v).Elem(), 0)
}

// addressCounts is whether a t is written differently where it has an
// address, which the value Marshal is given never has: somewhere in it,
// and not behind a pointer, a slice, a map or an interface, whose values
// have an address or have none wherever they are, is a type that only its
// pointer writes (see newEncoder).
func addressCounts(t reflect.Type) bool {
	writes := func(t reflect.Type) bool { return t.Implements(jsonMarshaler) || t.Implements(textMarshaler) }
	switch t.Kind() {
	case reflect.Interface, reflect.Pointer, reflect.Slice, reflect.Map:
		return false
	}
	if writes(t) {
		return false
	}
	if writes(reflect.PointerTo(t)) {
		return true
	}
	switch t.Kind() {
	case reflect.Array:
		return addressCounts(t.Elem())
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if addressCounts(t.Field(i).Type) {
				return true
			}
		}
	}
	return false
}

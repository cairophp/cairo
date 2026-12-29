package pbwire

import (
	"math"
	"strconv"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/cairophp/cairo/internal/wire"
)

// Normal returns the value that PHP gave for a message of this type as
// protojson can read it. Two things of PHP's have another form there, and
// only the type of the place tells which: an array that crossed as a list
// (PHP has one empty array, and one with the keys 0, 1, 2, ... is a list to
// it) is an object where a message, a map or a google.protobuf.Struct is
// expected, and a float that is no number is the text "NaN", "Infinity" or
// "-Infinity". What protojson refuses is left as it is, for protojson to
// report. It is for the messages that AppendProto leaves to protojson.
func Normal(md protoreflect.MessageDescriptor, value wire.Raw) wire.Raw {
	n := normalizer{encoder{in: value}}
	out, ok := n.message(make([]byte, 0, len(value)), md, 0)
	if !ok || n.i != len(value) {
		return value
	}
	return out
}

type normalizer struct{ encoder }

// copied appends the next value as it is.
func (n *normalizer) copied(b []byte) ([]byte, bool) {
	size, err := wire.Size(n.in[n.i:])
	if err != nil {
		return b, false
	}
	n.i += size
	return append(b, n.in[n.i-size:n.i]...), true
}

func (n *normalizer) next(tag byte) bool {
	return n.i < len(n.in) && n.in[n.i] == tag
}

func (n *normalizer) message(b []byte, md protoreflect.MessageDescriptor, depth int) ([]byte, bool) {
	switch md.FullName() {
	case "google.protobuf.Value", "google.protobuf.ListValue":
		return n.copied(b)
	case "google.protobuf.DoubleValue", "google.protobuf.FloatValue":
		return n.float(b)
	case "google.protobuf.Struct":
		return n.object(b, depth, func(b, _ []byte) ([]byte, bool) { return n.copied(b) })
	}
	fields := md.Fields()
	return n.object(b, depth, func(b, name []byte) ([]byte, bool) {
		fd := fields.ByJSONName(string(name))
		if fd == nil {
			fd = fields.ByTextName(string(name))
		}
		switch {
		case fd == nil:
			return n.copied(b)
		case fd.IsMap():
			return n.object(b, depth+1, func(b, _ []byte) ([]byte, bool) {
				return n.single(b, fd.MapValue(), depth+2)
			})
		case fd.IsList():
			return n.list(b, fd, depth+1)
		}
		return n.single(b, fd, depth+1)
	})
}

// object appends the next value, a map if it is one or a list, with each of
// its values as value appends it, and any other value as it is.
func (n *normalizer) object(b []byte, depth int, value func(b, key []byte) ([]byte, bool)) ([]byte, bool) {
	if !n.next(wire.TagMap) && !n.next(wire.TagList) {
		return n.copied(b)
	}
	count, isList, ok := n.entries(depth)
	if !ok {
		return b, false
	}
	b = wire.AppendMap(b, count)
	for i := range count {
		key := strconv.AppendInt(nil, int64(i), 10)
		if !isList {
			if key, ok = n.bytes(); !ok {
				return b, false
			}
		}
		if b, ok = value(wire.AppendKey(b, string(key)), key); !ok {
			return b, false
		}
	}
	return b, true
}

func (n *normalizer) list(b []byte, fd protoreflect.FieldDescriptor, depth int) ([]byte, bool) {
	if !n.next(wire.TagList) {
		return n.copied(b)
	}
	count, ok := n.count(wire.TagList, depth)
	if !ok {
		return b, false
	}
	b = wire.AppendList(b, count)
	for range count {
		if b, ok = n.single(b, fd, depth+1); !ok {
			return b, false
		}
	}
	return b, true
}

func (n *normalizer) single(b []byte, fd protoreflect.FieldDescriptor, depth int) ([]byte, bool) {
	switch fd.Kind() {
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return n.message(b, fd.Message(), depth)
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return n.float(b)
	}
	return n.copied(b)
}

func (n *normalizer) float(b []byte) ([]byte, bool) {
	if !n.next(wire.TagFloat) {
		return n.copied(b)
	}
	n.i++
	bits, ok := n.u64()
	switch f := math.Float64frombits(bits); {
	case math.IsNaN(f):
		return wire.AppendString(b, "NaN"), ok
	case math.IsInf(f, 1):
		return wire.AppendString(b, "Infinity"), ok
	case math.IsInf(f, -1):
		return wire.AppendString(b, "-Infinity"), ok
	default:
		return wire.AppendFloat(b, f), ok
	}
}

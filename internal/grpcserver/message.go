package grpcserver

import (
	"bytes"
	"encoding/json"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/cairophp/cairo/internal/pbwire"
	"github.com/cairophp/cairo/internal/wire"
)

// Message converts the messages of one type between protobuf's bytes and
// the array PHP has for them, which is protojson's. pbwire does it directly
// for the common cases; a type or a value it leaves alone goes through a
// message object and JSON text, and so does every error, so that what a
// client and a handler see is protojson's either way.
type Message struct {
	desc protoreflect.MessageDescriptor
	plan *pbwire.Plan // nil for a type that only protojson converts
}

func NewMessage(desc protoreflect.MessageDescriptor) Message {
	return Message{desc, pbwire.Compile(desc)}
}

// maxPHP is about how much of a PHP thread's memory the array of one
// received message may take: 8 times the largest message gRPC receives, and
// a quarter of PHP's default memory_limit. A message's array is much larger
// than its bytes, because it has every field of every message in it: a
// message with nothing set is no bytes, and an array of all its defaults.
const maxPHP = 32 << 20

// ToPHP appends the array of an encoded message that was received, as a
// value in internal/wire's form. Its error is a gRPC status: INTERNAL for
// bytes that are no message, as grpc-go has it, and RESOURCE_EXHAUSTED for
// a message whose array a PHP thread should not be given, because it is
// too large or nested deeper than PHP decodes.
func (m Message) ToPHP(b, data []byte) ([]byte, error) {
	if m.plan != nil {
		if out, ok := m.plan.AppendWire(b, data); ok {
			if len(out)-len(b) <= maxPHP/wire.Densest {
				return out, nil // the usual message, which nobody measures
			}
			return fitting(b, out)
		}
	}
	msg := dynamicpb.NewMessage(m.desc)
	if err := unmarshal(data, msg); err != nil {
		return b, status.Errorf(codes.Internal, "grpc: failed to unmarshal the received message: %v", err)
	}
	text, err := protojson.MarshalOptions{EmitUnpopulated: true}.Marshal(msg)
	if err != nil {
		return b, status.Errorf(codes.Internal, "grpc: failed to unmarshal the received message: %v", err)
	}
	if len(text) <= wire.JSONDepth {
		return wire.AppendJSON(b, text), nil // too short to be deep or large
	}
	return fitting(b, wire.AppendJSON(b, text))
}

// fitting returns out, the value appended to b, when it may go to PHP.
func fitting(b, out []byte) ([]byte, error) {
	if err := wire.Fits(out[len(b):], maxPHP); err != nil {
		return b, status.Errorf(codes.ResourceExhausted, "grpc: received message is too large or nested too deep for PHP: %v", err)
	}
	return out, nil
}

var emptyList = wire.AppendList(nil, 0)

// unmarshal is proto.Unmarshal for bytes from the network. protobuf-go
// (1.36.12) panics on a map entry whose key comes again with another wire
// type; that is a message to refuse like any other damaged one.
func unmarshal(data []byte, msg proto.Message) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("proto: %v", v)
		}
	}()
	return proto.Unmarshal(data, msg)
}

// FromPHP returns the encoding of the message that PHP gave as value. No
// value, null and an empty array are the message with nothing set, but for a
// google.protobuf.Value, which has a null and an empty list of its own.
func (m Message) FromPHP(value wire.Raw) ([]byte, error) {
	if len(value) == 0 || m.desc.FullName() != "google.protobuf.Value" && (value[0] == wire.TagNull || bytes.Equal(value, emptyList)) {
		return nil, nil
	}
	if m.plan != nil {
		if out, ok := m.plan.AppendProto(make([]byte, 0, len(value)), value); ok {
			return out, nil
		}
	}
	var text json.RawMessage
	if err := wire.Unmarshal(pbwire.Normal(m.desc, value), &text); err != nil {
		return nil, err
	}
	msg := dynamicpb.NewMessage(m.desc)
	if err := protojson.Unmarshal(text, msg); err != nil {
		return nil, err
	}
	return proto.Marshal(msg)
}

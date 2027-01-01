// Package wire encodes the events Go sends to PHP threads. C decodes them
// straight into PHP arrays (internal/core/wire.c), so a request costs no
// JSON text, no json_decode() and no base64 for its body.
//
// A value is a one-byte tag and its payload, little-endian:
//
//	TagNull, TagFalse, TagTrue
//	TagInt    int64
//	TagFloat  float64
//	TagString uint32 length, bytes (binary-safe)
//	TagList   uint32 count, values
//	TagMap    uint32 count, (uint32 key length, key bytes, value) pairs
//	TagJSON   uint32 length, JSON text (decoded by PHP's json extension)
//	TagRecord uint16 number, values
//
// A record is a map whose keys the C decoder of the same binary has under
// the number (record.go): only an Encoder writes one, for that decoder, and
// it is no part of the format that Version counts.
//
// The C decoder checks every length against the buffer and limits nesting.
//
// The arguments of a Go operation come the other way in the same form: C
// encodes the PHP array (wire.c), and Unmarshal reads it into the
// operation's struct.
package wire

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"sort"
)

// Version counts the changes to the format that code outside this
// repository would have to follow. testdata/vectors.txt is the format in
// examples: values that every decoder reads the same, and bytes that every
// decoder refuses.
const Version = 1

// Tags; keep in sync with internal/core/wire.h.
const (
	TagNull   = 0
	TagFalse  = 1
	TagTrue   = 2
	TagInt    = 3
	TagFloat  = 4
	TagString = 5
	TagList   = 6
	TagMap    = 7
	TagJSON   = 8
	TagRecord = 9
)

// MaxDepth is how deep lists and maps may nest in a value. The C decoder
// takes a few levels more (WIRE_WRAP_DEPTH), so that a value of this depth
// still decodes inside the event that brings it to PHP.
const MaxDepth = 64

// Raw is one encoded value as it is. Unmarshal gives a Raw the bytes of its
// value, a part of the data and not a copy, and AppendValue appends them
// unchanged: how an operation takes or returns a value that something else
// reads or wrote.
type Raw []byte

// Event is what Engine.Dispatch sends to a PHP thread. It appends itself as
// a map, with "id" and, when deadline > 0, "deadline" among its entries: the
// tick of the thread's clock at which the call ends (CLOCK_MONOTONIC in
// nanoseconds, hrtime() in PHP), as an integer. Not a time of day, which
// the system's clock would have to stand still for.
type Event interface {
	AppendWire(b []byte, id int64, deadline int64) []byte
}

// TailEvent is an Event whose last entry is raw bytes that AppendWire leaves
// out: it ends with AppendTail, and the engine puts Tail's bytes behind what
// AppendWire appended, straight in the message for the thread, or has the
// thread read a large body where it is. Nobody writes to those bytes until
// the request is over.
type TailEvent interface {
	Event
	Tail() []byte
}

// KeptEvent is an Event with something that PHP reads while it has the
// request (the files of a form), and that the caller of Dispatch takes away
// once Dispatch has returned. Where that is before PHP is done, because the
// caller's context ended, the engine calls Keep before it returns: what the
// event holds then stays until the engine calls done.
type KeptEvent interface {
	Event
	Keep() (done func())
}

// Lent is the body of an answer in memory that its reader has to give back,
// for one goroutine at a time. It can be a string of PHP's, which counts
// against the memory of a PHP thread, and whose thread waits for it before
// it ends: nobody waits for a client while it is lent.
type Lent interface {
	// Keep returns the body from byte from on, in memory that may be held
	// for as long as a client takes to read it: it is copied if need be.
	// The body as it was is not read any more.
	Keep(from int) []byte
	// Release gives the body back, or what Keep returned. Calling it again
	// does nothing.
	Release()
}

// AppendTail appends the tag and length of n raw bytes that come behind b.
func AppendTail(b []byte, n int) []byte {
	return binary.LittleEndian.AppendUint32(append(b, TagString), uint32(n))
}

func AppendNull(b []byte) []byte { return append(b, TagNull) }

func AppendBool(b []byte, v bool) []byte {
	if v {
		return append(b, TagTrue)
	}
	return append(b, TagFalse)
}

func AppendInt(b []byte, v int64) []byte {
	return binary.LittleEndian.AppendUint64(append(b, TagInt), uint64(v))
}

// length is n as the format writes a length or a count. 4 GiB or more has
// none, and cut to 32 bits it would frame the rest of the value as more
// values: that is a mistake of the caller's, and a panic, as the C and Rust
// encoders refuse it. Marshal checks first and returns an error.
func length(n int) uint32 {
	if uint64(n) > math.MaxUint32 {
		panic(errTooLong)
	}
	return uint32(n)
}

var errTooLong = errors.New("wire: a value of 4 GiB or more has no length in the wire format")

func AppendFloat(b []byte, v float64) []byte {
	return binary.LittleEndian.AppendUint64(append(b, TagFloat), math.Float64bits(v))
}

func AppendString(b []byte, s string) []byte {
	b = binary.LittleEndian.AppendUint32(append(b, TagString), length(len(s)))
	return append(b, s...)
}

func AppendBytes(b []byte, s []byte) []byte {
	b = binary.LittleEndian.AppendUint32(append(b, TagString), length(len(s)))
	return append(b, s...)
}

// BeginPacked starts a string whose bytes are a value of this format, which
// the caller appends next: PHP decodes it only when somebody asks for it.
// EndPacked, with the length of b that BeginPacked returned, ends it.
func BeginPacked(b []byte) []byte {
	return binary.LittleEndian.AppendUint32(append(b, TagString), 0)
}

func EndPacked(b []byte, begun int) []byte {
	binary.LittleEndian.PutUint32(b[begun-4:], length(len(b)-begun))
	return b
}

// AppendJSON appends JSON text that PHP decodes as it would json_decode().
func AppendJSON(b []byte, raw []byte) []byte {
	b = binary.LittleEndian.AppendUint32(append(b, TagJSON), length(len(raw)))
	return append(b, raw...)
}

func AppendList(b []byte, n int) []byte {
	return binary.LittleEndian.AppendUint32(append(b, TagList), length(n))
}

func AppendMap(b []byte, n int) []byte {
	return binary.LittleEndian.AppendUint32(append(b, TagMap), length(n))
}

// AppendKey appends a map key; its value follows.
func AppendKey(b []byte, k string) []byte {
	b = binary.LittleEndian.AppendUint32(b, length(len(k)))
	return append(b, k...)
}

// AppendHeader appends HTTP headers as a map of lists, in key order.
func AppendHeader(b []byte, h http.Header) []byte {
	var few [32]string // a request's names fit here, so sorting them allocates nothing
	keys := few[:0]
	for k := range h {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	b = AppendMap(b, len(keys))
	for _, k := range keys {
		b = AppendKey(b, k)
		b = AppendList(b, len(h[k]))
		for _, v := range h[k] {
			b = AppendString(b, v)
		}
	}
	return b
}

// AppendValue appends v. Common Go types are encoded directly; anything
// else goes as JSON.
func AppendValue(b []byte, v any) []byte {
	switch v := v.(type) {
	case nil:
		return AppendNull(b)
	case bool:
		return AppendBool(b, v)
	case int:
		return AppendInt(b, int64(v))
	case int32:
		return AppendInt(b, int64(v))
	case int64:
		return AppendInt(b, v)
	case float64:
		return AppendFloat(b, v)
	case string:
		return AppendString(b, v)
	case []byte:
		return AppendBytes(b, v)
	case json.RawMessage:
		if v == nil {
			return AppendNull(b)
		}
		return AppendJSON(b, v)
	case Raw:
		if len(v) == 0 {
			return AppendNull(b)
		}
		return append(b, v...)
	case []Raw:
		b = AppendList(b, len(v))
		for _, x := range v {
			b = AppendValue(b, x)
		}
		return b
	case []string:
		b = AppendList(b, len(v))
		for _, s := range v {
			b = AppendString(b, s)
		}
		return b
	case []any:
		b = AppendList(b, len(v))
		for _, x := range v {
			b = AppendValue(b, x)
		}
		return b
	case []map[string]any:
		b = AppendList(b, len(v))
		for _, x := range v {
			b = AppendValue(b, x)
		}
		return b
	case map[string]any:
		b = AppendMap(b, len(v))
		for _, k := range sortedKeys(v) {
			b = AppendValue(AppendKey(b, k), v[k])
		}
		return b
	case map[string]string:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b = AppendMap(b, len(keys))
		for _, k := range keys {
			b = AppendString(AppendKey(b, k), v[k])
		}
		return b
	case http.Header:
		return AppendHeader(b, v)
	case map[string][]string:
		return AppendHeader(b, v)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return AppendNull(b)
	}
	return AppendJSON(b, raw)
}

// Encode returns v encoded on its own.
func Encode(v any) []byte { return AppendValue(nil, v) }

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

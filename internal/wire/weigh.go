package wire

import (
	"errors"
	"fmt"
	"math/bits"
)

// What a value takes of PHP's memory once C has decoded it, in bytes, on a
// 64-bit PHP 8: an estimate that is rather too high than too low. PHP's
// allocator rounds a block up to the next of its sizes, a quarter more at
// most, which what grows with a count has added.
const (
	phpArray  = 56 // an array, before its values
	phpItem   = 16 // room for one value of a list
	phpEntry  = 36 // room for one value under a key
	phpString = 32 // a string, before its bytes; one of 0 or 1 bytes is shared
	phpRoom   = 8  // an array has room for 8 values from its first one on
)

// Densest is more than one byte of a value without JSON text can take of
// PHP's memory: a list in a list, 5 bytes for each, takes 45 times that. A
// value of n bytes fits in n*Densest without a look at it.
const Densest = 64

// JSONDepth is how deep arrays and objects may nest in the JSON text of
// AppendJSON: what PHP's parser takes.
const JSONDepth = 512

var (
	// ErrTooLarge is Fits's for a value that takes more memory than it may.
	ErrTooLarge = errors.New("wire: the value takes too much of PHP's memory")
	// ErrTooDeep is Fits's for JSON text that PHP's parser refuses.
	ErrTooDeep = fmt.Errorf("wire: JSON nested deeper than %d", JSONDepth)
)

// Fits says whether the encoded value v may go to a PHP thread: nil when C
// decodes it into about max bytes of the thread's memory at most. A value
// made from what a client sent is checked here, because the thread decodes
// it in its loop, where a value that does not decode, or one that exhausts
// memory_limit, is every request's problem.
func Fits(v []byte, max int) error {
	r := reader{b: v}
	n, err := r.weigh(0)
	switch {
	case err != nil:
		return err
	case r.i != len(v):
		return errors.New("wire: bytes left after the value")
	case n > max:
		return ErrTooLarge
	}
	return nil
}

func (r *reader) weigh(depth int) (int, error) {
	tag, err := r.tag()
	if err != nil {
		return 0, err
	}
	switch tag {
	case TagNull, TagFalse, TagTrue:
		return 0, nil
	case TagInt, TagFloat:
		_, err = r.u64()
		return 0, err
	case TagString:
		s, err := r.bytes()
		return stringSize(len(s)), err
	case TagJSON:
		s, err := r.bytes()
		if err != nil {
			return 0, err
		}
		return weighJSON(s)
	case TagList, TagMap:
		n, err := r.count(depth)
		size := arraySize(n, tag == TagMap)
		for i := 0; i < n && err == nil; i++ {
			var key []byte
			if tag == TagMap {
				key, err = r.bytes()
				size += phpString + len(key) + len(key)/4
			}
			if err == nil {
				var v int
				v, err = r.weigh(depth + 1)
				size += v
			}
		}
		return size, err
	}
	return 0, fmt.Errorf("wire: unknown tag %d", tag)
}

func stringSize(n int) int {
	if n <= 1 {
		return 0
	}
	return phpString + n + n/4
}

// arraySize is an array of n values: its room grows by doubling.
func arraySize(n int, keyed bool) int {
	if n <= 0 {
		return phpArray
	}
	room := max(phpRoom, 1<<bits.Len(uint(n-1)))
	if keyed {
		return phpArray + room*phpEntry*5/4
	}
	return phpArray + (room*phpItem+8)*5/4
}

// weighJSON is weigh for JSON text, which PHP's json extension decodes. The
// text is protojson's: it is not checked to be JSON, only measured.
func weighJSON(text []byte) (int, error) {
	var (
		size, depth int
		values      [JSONDepth + 1]int32 // of each array and object that is open
	)
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch c {
		case ' ', '\t', '\n', '\r', ':':
			continue
		case ',':
			values[depth]++
			continue
		case '}', ']':
			if depth == 0 {
				return 0, errors.New("wire: JSON text closes what it did not open")
			}
			size += arraySize(int(values[depth]), c == '}')
			depth--
			continue
		case '"':
			start := i + 1
			for i++; i < len(text) && text[i] != '"'; i++ {
				if text[i] == '\\' {
					i++
				}
			}
			size += stringSize(i - start + 2)
		}
		// A value, or a key, begins or goes on: its array is not empty.
		if values[depth] == 0 {
			values[depth] = 1
		}
		if c == '{' || c == '[' {
			if depth == JSONDepth {
				return 0, ErrTooDeep
			}
			depth++
			values[depth] = 0
		}
	}
	return size, nil
}

package sapi

import (
	"bytes"
	"io"
	"testing"
	"testing/iotest"
)

// A read of an exact length has memory for what has arrived, not for the
// length that was asked for.
func TestReadExactGrowsWithWhatArrives(t *testing.T) {
	data := bytes.Repeat([]byte("cairo"), 40000)
	for _, tc := range []struct {
		name    string
		r       io.Reader
		n       int
		want    int
		wantErr error
	}{
		{"all at once", bytes.NewReader(data), len(data), len(data), nil},
		{"a byte at a time", iotest.OneByteReader(bytes.NewReader(data[:70000])), 70000, 70000, nil},
		{"less than a first piece", bytes.NewReader(data), 10, 10, nil},
		{"the peer leaves early", bytes.NewReader(data[:10]), netMaxRead, 10, io.ErrUnexpectedEOF},
		{"the peer says nothing", bytes.NewReader(nil), netMaxRead, 0, io.EOF},
		{"an error with the last bytes", iotest.DataErrReader(bytes.NewReader(data[:10])), 10, 10, nil},
	} {
		out, err := readExact(tc.r, tc.n)
		if err != tc.wantErr || len(out) != tc.want || !bytes.Equal(out, data[:len(out)]) {
			t.Errorf("%s: %d bytes, %v; want %d, %v", tc.name, len(out), err, tc.want, tc.wantErr)
		}
		if tc.wantErr != nil && cap(out) > netReadAhead {
			t.Errorf("%s: %d bytes of memory for %d that arrived", tc.name, cap(out), len(out))
		}
	}
}

package httpserver

import (
	"bytes"
	"fmt"
	"io"
	"sync"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
)

// zstdWindow is how far back a zstd stream may refer, which is what its
// reader must keep: Caddy's choice, far below the 8 MiB a browser may
// refuse (RFC 9659).
const zstdWindow = 128 << 10

// brotliWindow is the same for Brotli, as a power of two: 256 KiB. With its
// own default of 4 MiB an encoder holds 9.7 MB where this one holds 2, and
// takes half again as long for a page.
const brotliWindow = 18

// keptBuffer is the largest buffer of a compressed answer that is kept for
// the next one.
const keptBuffer = 256 << 10

// Default levels: the fastest of zstd and of gzip for an answer made for one
// request. On a rendered page of 24 KB, zstd 3 and gzip 5 (Caddy's) cost 161
// and 151 us of CPU where these cost 102 and 80, for answers 4 and 6% larger:
// an encoder's tables are cold after PHP ran, and the smaller ones cost less
// to come back to. Brotli is for what is compressed once; below 5 it is
// slower than gzip here and no smaller.
var defaultLevels = [numEncodings]int{encZstd: 1, encBr: 5, encGzip: 1}

// levelRange is what each encoding takes: zstd's own levels (the encoder
// has four speeds, and takes the nearest), Brotli's qualities and gzip's.
var levelRange = [numEncodings][2]int{encZstd: {1, 22}, encBr: {0, 11}, encGzip: {1, 9}}

// streamEncoder compresses what is written to it onto the writer it was
// reset to. An open one holds its history and tables: megabytes.
type streamEncoder interface {
	io.Writer
	Flush() error
	Close() error
	Reset(io.Writer)
}

// encoders compress for one server, at its levels.
type encoders struct {
	// whole compresses a body it is given whole, on as many encoders of
	// its own as there are CPUs: no answer holds one while its client reads.
	whole   *zstd.Encoder
	streams [numEncodings]sync.Pool // streamEncoder
	buffers sync.Pool               // *[]byte
}

func newEncoders(levels [numEncodings]int) (*encoders, error) {
	options := []zstd.EOption{
		zstd.WithWindowSize(zstdWindow),
		zstd.WithZeroFrames(true),
		zstd.WithEncoderLevel(zstd.EncoderLevelFromZstd(levels[encZstd])),
	}
	whole, err := zstd.NewWriter(nil, options...)
	if err != nil {
		return nil, fmt.Errorf("zstd: %w", err)
	}
	e := &encoders{whole: whole}
	// One goroutine's own encoder works on that goroutine.
	streaming := append(options[:len(options):len(options)], zstd.WithEncoderConcurrency(1))
	e.streams[encZstd].New = func() any {
		w, _ := zstd.NewWriter(nil, streaming...) // the options made whole
		return w
	}
	e.streams[encBr].New = func() any {
		return brotli.NewWriterOptions(nil, brotli.WriterOptions{Quality: levels[encBr], LGWin: brotliWindow})
	}
	e.streams[encGzip].New = func() any {
		w, _ := gzip.NewWriterLevel(nil, levels[encGzip]) // the level was checked
		return w
	}
	e.buffers.New = func() any { return new([]byte) }
	return e, nil
}

// open returns an encoder of enc that writes to w, for close.
func (e *encoders) open(enc encoding, w io.Writer) streamEncoder {
	s := e.streams[enc].Get().(streamEncoder)
	s.Reset(w)
	return s
}

// close ends what s wrote and keeps s for the next answer. An encoder
// whose answer did not end well is not kept: something may still write to
// it, and the next client would get those bytes.
func (e *encoders) close(enc encoding, s streamEncoder, clean bool) error {
	if !clean {
		return nil
	}
	err := s.Close()
	s.Reset(nil)
	e.streams[enc].Put(s)
	return err
}

// encodeAll appends src, compressed with enc, to dst[:0].
func (e *encoders) encodeAll(enc encoding, dst, src []byte) []byte {
	if enc == encZstd {
		return e.whole.EncodeAll(src, dst[:0])
	}
	out := bytes.NewBuffer(dst[:0])
	s := e.open(enc, out)
	_, _ = s.Write(src)       // a bytes.Buffer takes every write,
	_ = e.close(enc, s, true) // and the trailer
	return out.Bytes()
}

// buffer lends a buffer for one compressed answer; release gives it back.
func (e *encoders) buffer() *[]byte { return e.buffers.Get().(*[]byte) }

func (e *encoders) release(b *[]byte) {
	if cap(*b) <= keptBuffer {
		e.buffers.Put(b)
	}
}

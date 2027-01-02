package httpserver

import (
	"bytes"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// packed is the body of a kept response in each encoding a client has
// asked for: compressed once, for every request it answers after that.
type packed struct {
	once [numEncodings]sync.Once
	body [numEncodings][]byte // nil where the encoding made it no shorter
}

// keep prepares r, which outlives its request, for writeKept. Not an answer
// that the cache will not keep: it is compressed for its one request, with
// what an answer of one request is compressed with.
func (c *compressor) keep(r *response, p *cachePolicy) {
	if c != nil && p.shareable(r) {
		r.packed = new(packed)
	}
}

// write sends r, the answer to one request. Where a writer that compresses
// is around w (handler), the body goes to it whole, with its length, which
// says so (compressWriter.begin): that writer paces what it writes.
func (c *compressor) write(w http.ResponseWriter, req *http.Request, r *response, pace time.Duration) {
	if c == nil || !transformable(req) {
		r.write(w, req, pace)
		return
	}
	if len(r.body) > 0 && len(r.header["Content-Length"]) == 0 && len(w.Header()["Content-Length"]) == 0 {
		w.Header()["Content-Length"] = []string{strconv.Itoa(len(r.body))}
	}
	r.write(w, nil, 0)
}

// writeKept sends r, the cache's entry for key, in the smallest encoding
// the client takes: made at its first request and kept with the entry.
// What it cannot send so goes the way of any answer.
func (c *compressor) writeKept(w http.ResponseWriter, req *http.Request, r *response, cache *responseCache, key string, pace time.Duration) {
	if c == nil || r.packed == nil || len(r.body) < c.minBytes || !transformable(req) || !c.encodable(r.status, r.header) {
		c.write(w, req, r, pace)
		return
	}
	enc := parseAccept(req.Header["Accept-Encoding"]).pick(c.once)
	if enc == encNone {
		c.write(w, req, r, pace)
		return
	}
	p := r.packed
	p.once[enc].Do(func() {
		if b := c.enc.encodeAll(enc, nil, r.body); len(b) < len(r.body) {
			p.body[enc] = bytes.Clone(b) // of its own length: the cache counts it
			cache.grow(key, r, len(b))
		}
	})
	if p.body[enc] == nil {
		c.write(w, req, r, pace)
		return
	}
	h := w.Header()
	r.head(h)
	vary(h)
	encode(h, enc, len(p.body[enc]))
	w.WriteHeader(r.status)
	_, _ = w.Write(p.body[enc]) // the writer that compresses leaves it as it is, and paces it
}

// grow counts n more bytes for the entry of key, while it still holds r,
// and evicts as store does.
func (c *responseCache) grow(key string, r *response, n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok || el.Value.(*cacheEntry).resp != r {
		return
	}
	el.Value.(*cacheEntry).size += n
	c.bytes += n
	for c.bytes > c.maxBytes {
		c.remove(c.lru.Back())
	}
}

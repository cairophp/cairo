package httpserver

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Compression is $http->compress(): the answers that leave compressed for
// the clients that accept it.
type Compression struct {
	// Encodings are what an answer made for one request may be encoded
	// with, in the server's order of preference. Empty: zstd, then gzip,
	// and Brotli for the answers that are compressed once (a cached route's).
	Encodings []string `json:"encodings"`
	// MinBytes: a shorter body leaves as it is. Compressing costs some 30 us
	// of CPU whatever the size, and an answer that fits one packet already
	// gets no faster to its client.
	MinBytes int `json:"min_bytes"`
	// Types are the media types to compress: "text/html", or with one *
	// for any run of characters ("text/*", "application/*+json"). Empty:
	// compressibleTypes.
	Types []string `json:"types"`
	// Levels by encoding name; levelRange has their bounds.
	Levels map[string]int `json:"levels"`
	// SkipPrivate: an answer that is a signed-in client's own (it says
	// Cache-Control: private or no-store, to a request with a cookie or an
	// Authorization header) leaves as it is, so its compressed size tells
	// nothing of a secret in it next to text another site made the client
	// send (BREACH).
	SkipPrivate bool `json:"skip_private"`
}

const (
	maxCompressTypes = 64
	maxMediaType     = 127
	sseType          = "text/event-stream"
)

// compressibleTypes are the text-like types, as Caddy's encode has them:
// what is compressed already (images, archives, video) only costs CPU.
var compressibleTypes = []string{
	"text/*", "*+json", "*+xml",
	"application/json", "application/javascript", "application/x-javascript",
	"application/xml", "application/x-ndjson", "application/wasm", "application/x-protobuf",
	"application/eot", "application/font*", "application/opentype", "application/otf",
	"application/truetype", "application/ttf", "application/vnd.ms-fontobject",
	"application/x-opentype", "application/x-otf", "application/x-ttf",
	"font/ttf", "font/otf", "image/vnd.microsoft.icon", "image/x-icon",
}

// onceOrder is the order for a body that is compressed once and sent many
// times: the smallest first, whatever it costs to make.
var onceOrder = []encoding{encBr, encZstd, encGzip}

func (c *Compression) validate() error {
	if c == nil {
		return nil
	}
	seen := [numEncodings]bool{}
	for _, name := range c.Encodings {
		e, ok := encodingOf(name)
		if !ok || seen[e] {
			return fmt.Errorf("compress: encodings are zstd, br and gzip, each once; got %q", name)
		}
		seen[e] = true
	}
	if c.MinBytes < 0 {
		return fmt.Errorf("compress: minBytes cannot be negative")
	}
	if len(c.Types) > maxCompressTypes {
		return fmt.Errorf("compress: at most %d types", maxCompressTypes)
	}
	for _, t := range c.Types {
		if len(t) > maxMediaType || !strings.Contains(t, "/") || strings.Count(t, "*") > 1 || strings.ContainsAny(t, " ;,") {
			return fmt.Errorf("compress: %q is not a media type (text/html, text/*, application/*+json)", t)
		}
	}
	for name, level := range c.Levels {
		e, ok := encodingOf(name)
		if !ok {
			return fmt.Errorf("compress: levels are for zstd, br and gzip; got %q", name)
		}
		if r := levelRange[e]; level < r[0] || level > r[1] {
			return fmt.Errorf("compress: the level of %s is %d to %d; got %d", name, r[0], r[1], level)
		}
	}
	return nil
}

// mediaPattern is one of Compression.Types: a media type, lower case, cut
// at its *.
type mediaPattern struct {
	prefix, suffix string
	exact          bool
}

// compressor is a server's compression, made once from its declaration.
type compressor struct {
	each     []encoding // for an answer of one request
	once     []encoding // for a body that is kept
	minBytes int
	types    []mediaPattern
	enc      *encoders
	pace     time.Duration // how long a piece of a file has to leave through an encoder; 0 for no limit
	streams  atomic.Int64  // the stream encoders open now
	// skipPrivate is Compression.SkipPrivate.
	skipPrivate bool
}

// maxStreams bounds the answers that go through a stream encoder at once
// (a stream, a body with no length), which holds a megabyte or more for as
// long as its client reads: past it, such an answer leaves uncompressed.
const maxStreams = 128

// takeStream reports whether an answer may open a stream encoder, and
// counts it when it may.
func (c *compressor) takeStream() bool {
	if c.streams.Add(1) > maxStreams {
		c.streams.Add(-1)
		return false
	}
	return true
}

// newCompressor is nil for a server that does not compress. pace is the
// server's (served.pace).
func newCompressor(c *Compression, pace time.Duration) (*compressor, error) {
	if c == nil {
		return nil, nil
	}
	cp := &compressor{each: []encoding{encZstd, encGzip}, once: onceOrder, minBytes: c.MinBytes, pace: pace, skipPrivate: c.SkipPrivate}
	if len(c.Encodings) > 0 {
		cp.each, cp.once = nil, nil
		for _, name := range c.Encodings {
			e, _ := encodingOf(name)
			cp.each = append(cp.each, e)
		}
		for _, e := range onceOrder {
			if slices.Contains(cp.each, e) {
				cp.once = append(cp.once, e)
			}
		}
	}
	types := c.Types
	if len(types) == 0 {
		types = compressibleTypes
	}
	for _, t := range types {
		prefix, suffix, wild := strings.Cut(strings.ToLower(t), "*")
		cp.types = append(cp.types, mediaPattern{prefix: prefix, suffix: suffix, exact: !wild})
	}
	levels := defaultLevels
	for name, level := range c.Levels {
		e, _ := encodingOf(name)
		levels[e] = level
	}
	var err error
	cp.enc, err = newEncoders(levels)
	return cp, err
}

// compressible reports whether a body of the Content-Type ct is worth
// compressing. Never server-sent events: such an answer stays open for
// hours, and an open encoder holds megabytes for each client.
func (c *compressor) compressible(ct string) bool {
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	ct = strings.ToLower(strings.TrimSpace(ct)) // no copy of one that is lower case, as they are
	if ct == "" || ct == sseType {
		return false
	}
	for _, p := range c.types {
		if p.exact {
			if ct == p.prefix {
				return true
			}
			continue
		}
		if len(ct) >= len(p.prefix)+len(p.suffix) && strings.HasPrefix(ct, p.prefix) && strings.HasSuffix(ct, p.suffix) {
			return true
		}
	}
	return false
}

// encodable reports whether an answer with this status and head may be
// compressed: one with a body that nothing has encoded, of a type worth it,
// which its maker did not forbid to change (Cache-Control: no-transform).
// A part of a body (206) has the ranges of the bytes as they are.
func (c *compressor) encodable(status int, h http.Header) bool {
	if status < 200 || status == http.StatusNoContent || status == http.StatusPartialContent || status == http.StatusNotModified {
		return false
	}
	if len(h["Content-Encoding"]) > 0 || len(h["Content-Type"]) == 0 || !c.compressible(h["Content-Type"][0]) {
		return false
	}
	for _, v := range h["Cache-Control"] {
		if hasToken(v, "no-transform") {
			return false
		}
	}
	return true
}

// signedIn reports whether req carries what tells its client apart, for
// SkipPrivate: a cookie or credentials.
func (c *compressor) signedIn(req *http.Request) bool {
	return c.skipPrivate && (len(req.Header["Cookie"]) > 0 || len(req.Header["Authorization"]) > 0)
}

// private reports whether the answer is its client's own: Cache-Control
// private or no-store.
func private(h http.Header) bool {
	for _, v := range h["Cache-Control"] {
		if hasToken(v, "private") || hasToken(v, "no-store") {
			return true
		}
	}
	return false
}

// hasToken reports whether the comma-separated list holds token, in any case.
func hasToken(list, token string) bool {
	for list != "" {
		var item string
		item, list, _ = strings.Cut(list, ",")
		if strings.EqualFold(strings.TrimSpace(item), token) {
			return true
		}
	}
	return false
}

// vary tells caches that the answer depends on Accept-Encoding. A value
// slice of h may be the response cache's own, so it is replaced, never
// written to.
func vary(h http.Header) {
	old := h["Vary"]
	for _, v := range old {
		if hasToken(v, "Accept-Encoding") || strings.TrimSpace(v) == "*" {
			return
		}
	}
	h["Vary"] = append(old[:len(old):len(old)], "Accept-Encoding")
}

// encode gives h the head of a body encoded with enc: n bytes long, or of a
// length not known yet (-1). A strong ETag names the bytes, which are other
// bytes now, so it gets the encoding's name (restoreETags takes it off a
// request). Ranges would be those of the encoded bytes, which nobody can
// ask for.
func encode(h http.Header, enc encoding, n int) {
	h["Content-Encoding"] = encodingHeader[enc]
	delete(h, "Accept-Ranges")
	delete(h, "Content-Length")
	if n >= 0 {
		h["Content-Length"] = []string{strconv.Itoa(n)}
	}
	if tags := h["Etag"]; len(tags) == 1 && strings.HasPrefix(tags[0], `"`) && strings.HasSuffix(tags[0], `"`) && len(tags[0]) > 1 {
		h["Etag"] = []string{tags[0][:len(tags[0])-1] + etagSuffixes[enc]}
	}
}

// encodingHeader holds each Content-Encoding value once: net/http only
// reads a header's values.
var encodingHeader = [numEncodings][]string{{"zstd"}, {"br"}, {"gzip"}}

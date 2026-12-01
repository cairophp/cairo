package httpserver

import (
	"net/http"
	"strings"
)

// encoding is a content coding Cairo can answer with.
type encoding uint8

const (
	encZstd encoding = iota
	encBr
	encGzip
	numEncodings
	encNone = numEncodings
)

var encodingNames = [numEncodings]string{"zstd", "br", "gzip"}

// etagSuffixes end a strong ETag that encode() marked with its encoding.
var etagSuffixes = [numEncodings]string{`-zstd"`, `-br"`, `-gzip"`}

func encodingOf(name string) (encoding, bool) {
	for e, n := range encodingNames {
		if n == name {
			return encoding(e), true
		}
	}
	return encNone, false
}

// accepted is what a request's Accept-Encoding says of each encoding, in
// thousandths: 0 is refused or not named.
type accepted [numEncodings]int16

// parseAccept reads Accept-Encoding (RFC 9110, 12.5.3). A coding the client
// does not name has the weight of "*", or none; a weight that is not a
// number refuses its coding. Nothing is allocated, and what the header names
// besides is ignored.
func parseAccept(values []string) accepted {
	q := accepted{-1, -1, -1}
	star := int16(0)
	for _, v := range values {
		for v != "" {
			var item string
			item, v, _ = strings.Cut(v, ",")
			name, params, _ := strings.Cut(item, ";")
			name = strings.TrimSpace(name)
			weight := int16(1000)
			if params != "" {
				weight = parseWeight(params)
			}
			if name == "*" {
				star = weight
				continue
			}
			for e, n := range encodingNames {
				if strings.EqualFold(name, n) {
					q[e] = weight
				}
			}
		}
	}
	for e := range q {
		if q[e] < 0 {
			q[e] = star
		}
	}
	return q
}

// parseWeight reads ";q=0.5" without its semicolon: 0 to 1000, and 0 for
// anything that is not a weight of at most three decimals.
func parseWeight(s string) int16 {
	s = strings.TrimSpace(s)
	if len(s) < 3 || s[0] != 'q' && s[0] != 'Q' || s[1] != '=' {
		return 0
	}
	s = s[2:]
	if s[0] != '0' && s[0] != '1' || len(s) > 5 || len(s) > 1 && s[1] != '.' {
		return 0
	}
	n, scale := int16(s[0]-'0')*1000, int16(100)
	for _, c := range []byte(s[min(2, len(s)):]) {
		if c < '0' || c > '9' {
			return 0
		}
		n += int16(c-'0') * scale
		scale /= 10
	}
	if n > 1000 {
		return 0
	}
	return n
}

// pick is the encoding of order the client likes best: its own weights
// first, the server's order between equals. encNone when it takes none.
func (q accepted) pick(order []encoding) encoding {
	best, weight := encNone, int16(0)
	for _, e := range order {
		if q[e] > weight {
			best, weight = e, q[e]
		}
	}
	return best
}

// transformable reports whether an answer to req may be compressed at all.
// Not a request for a part of the answer, whose ranges are those of the
// bytes as they are, and not one that asks for another protocol (a
// WebSocket).
func transformable(req *http.Request) bool {
	return len(req.Header["Range"]) == 0 && len(req.Header["Upgrade"]) == 0
}

// restoreETags takes the encoding's name off the validators of a request
// that carry it. encode() adds it to a strong ETag, because the bytes differ
// by encoding, and PHP, which made the ETag, knows it without: so a client
// that comes back with ours still gets its 304 (If-None-Match), and its
// write is not refused (If-Match).
func restoreETags(h http.Header, q accepted) {
	for _, name := range [...]string{"If-None-Match", "If-Match"} {
		tags := h[name]
		for i, tag := range tags {
			for e, suffix := range etagSuffixes {
				if q[e] > 0 && strings.Contains(tag, suffix) {
					tag = strings.ReplaceAll(tag, suffix, `"`)
				}
			}
			tags[i] = tag
		}
	}
}

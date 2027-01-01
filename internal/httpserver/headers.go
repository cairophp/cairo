package httpserver

import (
	"net/http"
	"slices"
	"strings"

	"github.com/cairophp/cairo/internal/wire"
)

// appendHeaders writes the request's headers for PHP, leaving out those
// that PHP would take for another one. PHP has a header as HTTP_<NAME> with
// every character that is no letter or digit turned into "_", so
// X_Forwarded_For and X.Forwarded.For land on the name of X-Forwarded-For,
// after it, and replace what a proxy or Go itself (sendfile.go) put there. A
// name is letters, digits and "-" here, as for nginx and Apache when they
// hand a request to PHP. Two more never reach PHP: Proxy, which would be
// HTTP_PROXY, the variable that names a proxy for outgoing requests to much
// PHP code (httpoxy), and a Host field beside HTTP/2's :authority, which Go
// has in req.Host and which is what a cache key and SERVER_NAME are made of.
//
// The names go sorted, as they always have: the order PHP sees is the same
// for every request. The map is walked once, into room on the stack (a
// request has a dozen or two), and nothing is looked up again. Every way a
// request reaches PHP writes its headers here (event.AppendWire), packed: PHP
// makes no array of them until code asks for one.
func appendHeaders(b []byte, h http.Header) []byte {
	var room [32]field
	fields := room[:0]
	for name, values := range h {
		if plainHeader(name) {
			fields = append(fields, field{name, values})
		}
	}
	sortFields(fields)
	b = wire.AppendMap(b, len(fields))
	for _, f := range fields {
		b = wire.AppendList(wire.AppendKey(b, f.name), len(f.values))
		for _, v := range f.values {
			b = wire.AppendString(b, v)
		}
	}
	return b
}

type field struct {
	name   string
	values []string
}

// sortFields sorts a dozen or two in place, which is faster than the
// library's sort for so few. How many headers a request has is its client's
// choice, up to the server's limit for a request's head, and more than the
// room go to the library: they must not cost their square.
func sortFields(fields []field) {
	if len(fields) > 32 {
		slices.SortFunc(fields, func(a, b field) int { return strings.Compare(a.name, b.name) })
		return
	}
	for i := 1; i < len(fields); i++ {
		f, j := fields[i], i
		for ; j > 0 && fields[j-1].name > f.name; j-- {
			fields[j] = fields[j-1]
		}
		fields[j] = f
	}
}

func plainHeader(name string) bool {
	switch len(name) {
	case 0:
		return false
	case 4, 5:
		if strings.EqualFold(name, "Host") || strings.EqualFold(name, "Proxy") {
			return false
		}
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

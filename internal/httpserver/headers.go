package httpserver

import (
	"net/http"
	"strings"
)

// cleanHeaders drops the request headers that PHP would take for another
// one. PHP has a header as HTTP_<NAME> with every character that is no
// letter or digit turned into "_", so X_Forwarded_For and X.Forwarded.For
// land on the name of X-Forwarded-For, after it, and replace what a proxy
// or Go itself (sendfile.go) put there. A name is letters, digits and "-"
// here, as for nginx and Apache when they hand a request to PHP. Two more
// never reach PHP: Proxy, which would be HTTP_PROXY, the variable that
// names a proxy for outgoing requests to much PHP code (httpoxy), and a
// Host field beside HTTP/2's :authority, which Go has in req.Host and which
// is what a cache key and SERVER_NAME are made of.
func cleanHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		for name := range req.Header {
			if !plainHeader(name) {
				delete(req.Header, name)
			}
		}
		next.ServeHTTP(w, req)
	})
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

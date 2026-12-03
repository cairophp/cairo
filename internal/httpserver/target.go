package httpserver

import (
	"net/http"
	"strings"
)

// What a request's path may be before a route sees it. Go hands the path
// over decoded, so what a client wrote as %0A or %2F is a line break or a
// slash here.

// refuseControls answers 400 to a path with a control character in it: no
// file or route has one, and decoded into a log line, a header or a page it
// is the start of another.
func refuseControls(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		p := req.URL.Path
		for i := 0; i < len(p); i++ {
			if p[i] < 0x20 || p[i] == 0x7f {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
		}
		next.ServeHTTP(w, req)
	})
}

// leavesItsPlace reports whether a parameter of the route holds what only
// encoding puts there: a slash in a one-segment parameter (%2F) or a part
// that is "." or ".." (%2E%2E, ..%2F). The router splits and cleans the
// path as it is written and decodes after, so it redirects /a/../b and lets
// /a/%2E%2E/b through. A handler that joins such a parameter to a directory
// would leave it, so the path matches no route. Go keeps the raw path only
// when the client encoded more than it had to, so a usual request costs
// one compare.
func leavesItsPlace(req *http.Request, names, single []string) bool {
	if req.URL.RawPath == "" {
		return false
	}
	for _, name := range single {
		if strings.Contains(req.PathValue(name), "/") {
			return true
		}
	}
	for _, name := range names {
		for part := range strings.SplitSeq(req.PathValue(name), "/") {
			if part == "." || part == ".." {
				return true
			}
		}
	}
	return false
}

// rawPath is the path as the client wrote it, when that is not the decoded
// one: what PHP has in REQUEST_URI under every other server.
func rawPath(req *http.Request) string {
	if raw := req.URL.EscapedPath(); raw != req.URL.Path {
		return raw
	}
	return ""
}

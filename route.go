package cairo

import (
	"net/http"

	"github.com/cairophp/cairo/internal/funcs"
)

// Route registers a Go HTTP handler that answers a route by itself, with
// no PHP: server.php names it with Cairo\Http\GoRoute,
//
//	func init() {
//		cairo.Route("chirps.feed", http.HandlerFunc(feed))
//	}
//
//	$http->get('/api/v1/chirps', new GoRoute('chirps.feed'));
//
// and the HTTP server calls h for that route's requests, on the request's
// own goroutine. The route's path parameters are r.PathValue("name"). What
// Cairo does in Go still runs around it: the middleware of $http->use(),
// the metrics and traces, the route's timeout (r.Context() ends with it, or
// when the client leaves), compress(), and php.ini's post_max_size on the
// body. What PHP does does not: a framework's middleware, sessions and
// authentication are not there, so a handler that needs a user checks the
// request itself. A request is a client's: read every part of it as such.
//
// A panic answers 500 and is logged with the route's name; the server goes
// on. Call Route from init(). A name is a function's (lowercase words of
// letters, digits and underscores joined by dots, 64 bytes at most); one
// that is malformed or registered twice panics, as http.Handle does.
func Route(name string, h http.Handler) {
	funcs.RegisterRoute(funcs.Route{Name: name, Lang: funcs.Go, Handler: h})
}

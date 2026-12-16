package funcs

import (
	"fmt"
	"net/http"
	"sort"
)

// Lang is the language a native route is written in. server.php names it
// with the route (Cairo\Http\GoRoute, RustRoute), so that a reader always
// knows which one answers, and the server checks that it is so.
type Lang string

const (
	Go   Lang = "go"
	Rust Lang = "rust"
)

// Route is an HTTP handler compiled into the binary, which the HTTP server
// runs for a route that server.php declared with its name: no PHP runs for
// its requests.
type Route struct {
	Name    string
	Lang    Lang
	Handler http.Handler
	// WholeBody is for a handler that takes the request's body whole, not
	// as a stream (a Rust route: it crosses in one piece). The server then
	// reads it first, as it reads a body for PHP, within what it holds of
	// bodies at a time, and the handler's read finds it in memory.
	WholeBody bool
}

var routes = map[string]Route{}

// RegisterRoute adds a route's handler to the registry. Like Register, it is
// for init(): it panics on a malformed name, a name taken by another route
// (of either language) or a registry that has been read.
func RegisterRoute(r Route) {
	switch {
	case sealed.Load():
		panic("cairo: route " + r.Name + " registered after the start: register from init()")
	case !ValidName(r.Name):
		panic(fmt.Sprintf("cairo: %q is not a route name: lowercase words joined by dots, %d bytes at most", r.Name, MaxName))
	case r.Handler == nil:
		panic("cairo: route " + r.Name + " has no handler")
	case r.Lang != Go && r.Lang != Rust:
		panic("cairo: route " + r.Name + " has no language")
	}
	if had, taken := routes[r.Name]; taken {
		panic(fmt.Sprintf("cairo: route %s registered twice (a %s route has the name)", r.Name, had.Lang))
	}
	routes[r.Name] = r
}

// RouteNamed is the route registered under name, when there is one.
func RouteNamed(name string) (Route, bool) {
	sealed.Store(true)
	r, ok := routes[name]
	return r, ok
}

// Routes are the registered routes, sorted by name.
func Routes() []Route {
	sealed.Store(true)
	out := make([]Route, 0, len(routes))
	for _, r := range routes {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

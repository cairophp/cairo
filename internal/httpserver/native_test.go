package httpserver

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/spec"
)

func init() {
	funcs.RegisterRoute(funcs.Route{Name: "test.echo", Lang: funcs.Go, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		io.WriteString(w, r.PathValue("id")+" "+r.URL.Query().Get("q")+" "+string(body))
	})})
	funcs.RegisterRoute(funcs.Route{Name: "test.panics", Lang: funcs.Go, Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("a bug")
	})})
	// A route that takes its body whole, as a Rust route does.
	funcs.RegisterRoute(funcs.Route{Name: "test.whole", Lang: funcs.Go, WholeBody: true, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%d %s", r.ContentLength, body)
	})})
	// A Rust route as the registry has it: what answers is no matter here.
	funcs.RegisterRoute(funcs.Route{Name: "test.rusty", Lang: funcs.Rust, Handler: http.NotFoundHandler()})
	funcs.RegisterRoute(funcs.Route{Name: "test.rusty.whole", Lang: funcs.Rust, WholeBody: true, Handler: http.NotFoundHandler()})
}

// A Rust route's function gets a copy of its body: a server whose budget
// for bodies is under twice the largest body would refuse that body
// whenever it came, so it does not start.
func TestARustRouteNeedsItsBodyTwice(t *testing.T) {
	for _, c := range []struct {
		settings string
		err      string
	}{
		{`"inputs":{"post_max_size":8388608},"max_bodies":10485760`, "maxBodies() is 10485760 bytes and post_max_size 8388608"},
		{`"inputs":{"post_max_size":8388608},"max_bodies":16777216`, ""},
		{`"inputs":{"post_max_size":8388608}`, ""},
		{`"inputs":{"post_max_size":268435456}`, "maxBodies() is 268435456 bytes"},
		{`"inputs":{"post_max_size":0},"max_bodies":1024`, ""},
	} {
		for route, refused := range map[string]bool{`"rust":"test.rusty.whole"`: true, `"go":"test.whole"`: false} {
			s, err := spec.Parse([]byte(`{"extensions":{"http":[{"listen":":8080",` + c.settings + `,"routes":[{"method":"POST","path":"/a",` + route + `}]}]}}`))
			if err != nil {
				t.Fatal(err)
			}
			_, err = Declared(s, &spec.Claims{})
			want := ""
			if refused {
				want = c.err
			}
			if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
				t.Errorf("%s with %s: err = %v, want %q", route, c.settings, err, want)
			}
		}
	}
}

func TestNativeRoutesAreChecked(t *testing.T) {
	cases := map[string]struct {
		route string
		err   string // "" when the declaration is taken
	}{
		"go":              {`{"method":"GET","path":"/a/{id}","go":"test.echo"}`, ""},
		"rust":            {`{"method":"GET","path":"/a/{id}","rust":"test.rusty"}`, ""},
		"go names rust":   {`{"method":"GET","path":"/a","go":"test.rusty"}`, "test.rusty is a rust route, not a go one: declare it with RustRoute, not GoRoute"},
		"rust names go":   {`{"method":"GET","path":"/a","rust":"test.echo"}`, "test.echo is a go route, not a rust one: declare it with GoRoute, not RustRoute"},
		"not in binary":   {`{"method":"GET","path":"/a","go":"test.nowhere"}`, "this binary has no go route test.nowhere"},
		"not a name":      {`{"method":"GET","path":"/a","go":"Test Echo"}`, "not a route name"},
		"both languages":  {`{"method":"GET","path":"/a","go":"test.echo","rust":"test.rusty"}`, "names a Go and a Rust handler"},
		"cached":          {`{"method":"GET","path":"/a","go":"test.echo","cache":{"ttl":5}}`, "cache() is for a route that PHP answers"},
		"streamed body":   {`{"method":"POST","path":"/a","go":"test.echo","stream_body":true}`, "streamBody() is for a route that PHP answers"},
		"beside a php id": {`{"id":0,"method":"GET","path":"/a","go":"test.echo"},{"id":0,"method":"GET","path":"/b"}`, ""},
	}
	for name, c := range cases {
		s, err := spec.Parse([]byte(`{"extensions":{"http":[{"listen":":8080","routes":[` + c.route + `]}]}}`))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, err = Declared(s, &spec.Claims{})
		if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s: err = %v, want %q", name, err, c.err)
		}
	}
}

// nativeServer is the handler of a server with Go routes beside one that
// PHP answers.
func nativeServer(t *testing.T, php Dispatcher, postMax int64) http.Handler {
	t.Helper()
	h, _ := nativeServerHolding(t, php, postMax, 0)
	return h
}

// nativeServerHolding is nativeServer with maxBodies bytes of bodies in
// memory at a time (0: the default), and the intake that counts them.
func nativeServerHolding(t *testing.T, php Dispatcher, postMax, maxBodies int64) (http.Handler, *intake) {
	t.Helper()
	s, err := spec.Parse([]byte(`{"extensions":{"http":[{"listen":":8080","routes":[
		{"method":"POST","path":"/echo/{id}","go":"test.echo"},
		{"method":"GET","path":"/panics","go":"test.panics"},
		{"method":"POST","path":"/whole","go":"test.whole"},
		{"id":1,"method":"GET","path":"/page"}]}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	decls, err := Declared(s, &spec.Claims{})
	if err != nil {
		t.Fatal(err)
	}
	decls[0].Inputs.PostMaxSize = postMax
	in := newIntake(decls[0].Inputs, maxBodies, 0)
	h, _, err := decls[0].handler(php, slog.New(slog.DiscardHandler), nil, in)
	if err != nil {
		t.Fatal(err)
	}
	return h, in
}

func TestNativeRouteAnswersWithoutPHP(t *testing.T) {
	php := &pagePHP{}
	h := nativeServer(t, php, 16)
	req := get("/echo/7?q=x")
	req.Method, req.Body = http.MethodPost, io.NopCloser(strings.NewReader("hi"))
	res := serve(h, req)
	if body, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusOK || string(body) != "7 x hi" {
		t.Errorf("echo: %d %q", res.StatusCode, body)
	}
	if res := serve(h, get("/page")); res.StatusCode != http.StatusOK {
		t.Errorf("PHP's route beside it: %d", res.StatusCode)
	}
	if n := php.calls.Load(); n != 1 {
		t.Errorf("PHP was called %d times, want once (for /page alone)", n)
	}
}

func TestNativeRouteLimitsItsBody(t *testing.T) {
	h := nativeServer(t, &pagePHP{}, 16)
	big := strings.Repeat("x", 17)
	req := get("/echo/7")
	req.Method, req.Body, req.ContentLength = http.MethodPost, io.NopCloser(strings.NewReader(big)), int64(len(big))
	if res := serve(h, req); res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a body past post_max_size with its length: %d", res.StatusCode)
	}
	req = get("/echo/7")
	req.Method, req.Body, req.ContentLength = http.MethodPost, io.NopCloser(strings.NewReader(big)), -1
	if res := serve(h, req); res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a chunked body past post_max_size: %d", res.StatusCode)
	}
}

// A route that takes its body whole has it read by the server, as PHP has:
// within post_max_size and within the bodies the server holds at a time,
// which are given back when the handler returns.
func TestNativeRouteThatTakesItsBodyWhole(t *testing.T) {
	post := func(h http.Handler, body string, length int64) *http.Response {
		req := get("/whole")
		req.Method, req.Body, req.ContentLength = http.MethodPost, io.NopCloser(strings.NewReader(body)), length
		return serve(h, req)
	}
	h, in := nativeServerHolding(t, &pagePHP{}, 16, 0)
	for _, length := range []int64{5, -1} { // with its length, and chunked
		res := post(h, "hello", length)
		if body, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusOK || string(body) != "5 hello" {
			t.Errorf("a body of length %d: %d %q", length, res.StatusCode, body)
		}
	}
	if res := post(h, strings.Repeat("x", 17), 17); res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a body past post_max_size: %d", res.StatusCode)
	}
	if held := in.bodies.held.Load(); held != 0 {
		t.Errorf("%d bytes of bodies are still counted after their requests", held)
	}
	h, _ = nativeServerHolding(t, &pagePHP{}, 16, 8)
	if res := post(h, strings.Repeat("x", 9), 9); res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("a body past what the server holds: %d", res.StatusCode)
	}
}

func TestNativeRouteThatPanicsAnswers500(t *testing.T) {
	h := nativeServer(t, &pagePHP{}, 0)
	if res := serve(h, get("/panics")); res.StatusCode != http.StatusInternalServerError {
		t.Errorf("a handler that panics: %d", res.StatusCode)
	}
}

func TestNativeRouteKeepsParametersInTheirPlace(t *testing.T) {
	h := nativeServer(t, &pagePHP{}, 0)
	req := get("/echo/a%2Fb")
	req.Method = http.MethodPost
	if res := serve(h, req); res.StatusCode != http.StatusNotFound {
		t.Errorf("a parameter with an encoded slash: %d", res.StatusCode)
	}
}

package httpserver

import (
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
	// A Rust route as the registry has it: what answers is no matter here.
	funcs.RegisterRoute(funcs.Route{Name: "test.rusty", Lang: funcs.Rust, Handler: http.NotFoundHandler()})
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
	s, err := spec.Parse([]byte(`{"extensions":{"http":[{"listen":":8080","routes":[
		{"method":"POST","path":"/echo/{id}","go":"test.echo"},
		{"method":"GET","path":"/panics","go":"test.panics"},
		{"id":1,"method":"GET","path":"/page"}]}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	decls, err := Declared(s, &spec.Claims{})
	if err != nil {
		t.Fatal(err)
	}
	decls[0].Inputs.PostMaxSize = postMax
	h, _, err := decls[0].handler(php, slog.New(slog.DiscardHandler), nil, newIntake(decls[0].Inputs, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	return h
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

package httpserver

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/cairophp/cairo/internal/wire"
)

// seenPHP answers 200 and keeps the event of its last call as PHP gets it.
type seenPHP struct {
	fakePHP
	event []byte
}

func (p *seenPHP) DispatchLent(ctx context.Context, ev wire.Event) ([]byte, []byte, func(), error) {
	p.event = ev.AppendWire(nil, 1, 0)
	return p.fakePHP.DispatchLent(ctx, ev)
}

func declared(t *testing.T, decl Declaration, php Dispatcher) http.Handler {
	t.Helper()
	h, _, err := decl.handler(php, slog.New(slog.DiscardHandler), nil, newIntake(defaultInputs, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func status(h http.Handler, target string) int {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
	return w.Code
}

// A path is refused for a control character, a one-segment parameter never
// holds a slash and no parameter a part that goes up, and PHP gets the path
// as the client wrote it beside the decoded one.
func TestRequestTarget(t *testing.T) {
	php := &seenPHP{}
	h := declared(t, Declaration{Routes: []Route{
		{ID: 1, Method: "GET", Path: "/files/{name}"},
		{ID: 2, Method: "GET", Path: "/tree/{top}/{rest...}"},
	}}, php)
	for target, want := range map[string]int{
		"/files/a.txt":             200,
		"/files/a%20b.txt":         200,
		"/files/..%2Fserver.php":   404,
		"/files/a%2fb":             404,
		"/files/a%0Ab":             400,
		"/files/a%00":              400,
		"/files/%7F":               400,
		"/tree/a/b/c":              200,
		"/tree/a/b%2Fc":            200, // the rest of a path may hold one
		"/tree/a%2Fb/c":            404,
		"/nothing/a%0D%0Ab":        400,
		"/files/%E2%9C%93?x=%0A":   200, // the query is the app's to read
		"/files/caf%C3%A9%2Etxt":   200,
		"/files/a%5Cb":             200,
		"/tree/a/..%2F..%2Fsecret": 404,
		"/tree/a/%2E%2E/secret":    404,
		"/tree/%2e%2e/secret":      404,
		"/files/%2e%2e":            404,
		"/files/%2E":               404,
		"/files/..a":               200,
		"/files/%2E%2Ehidden":      200,
		"/tree/a/b%2F...%2Fc":      200,
	} {
		if got := status(h, target); got != want {
			t.Errorf("%s: %d, want %d", target, got, want)
		}
	}
	for target, raw := range map[string]string{
		"/files/a.txt":             "",
		"/files/%22%3E%3Cb%3E":     "/files/%22%3E%3Cb%3E",
		"/files/%2561dmin":         "/files/%2561dmin",
		"/tree/a/b%2Fc%3Fd?e=1":    "/tree/a/b%2Fc%3Fd",
		"/files/a%20b":             "/files/a%20b",
		"/tree/x/caf%C3%A9":        "/tree/x/caf%C3%A9",
		"/files/%61":               "/files/%61",
		"/tree/a/b?q=%2F":          "",
		"/files/a+b":               "",
		"/tree/a/it's~(fine)!*,;=": "",
	} {
		if got := status(h, target); got != 200 {
			t.Errorf("%s: %d", target, got)
			continue
		}
		key := wire.AppendKey(nil, "raw_path")
		has := bytes.Contains(php.event, key)
		if has != (raw != "") || raw != "" && !bytes.Contains(php.event, wire.AppendString(key, raw)) {
			t.Errorf("%s: the event's raw path is not %q: %q", target, raw, php.event)
		}
	}
}

// Two spellings of one path are two requests to PHP, which sees the
// spelling: the answer to one is not the cache's answer to the other.
func TestCacheKeyIsTheRawPath(t *testing.T) {
	php := &fakePHP{}
	h := declared(t, Declaration{Routes: []Route{{ID: 1, Method: "GET", Path: "/tree/{top}/{rest...}", Cache: &RouteCache{TTL: 60}}}}, php)
	body := func(target string) string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
		return w.Body.String()
	}
	for _, c := range []struct{ target, want string }{
		{"/tree/a/b/c", "1"},
		{"/tree/a/b/c", "1"},
		{"/tree/a/b%2Fc", "2"},
		{"/tree/a/b/%63", "3"},
		{"/tree/a/b%2Fc", "2"},
	} {
		if got := body(c.target); got != c.want {
			t.Errorf("%s: answer %s, want %s", c.target, got, c.want)
		}
	}
}

// With a public directory beside sendfile(), an answer that names a file
// is still answered with the file, and a client's word on X-Sendfile still
// never reaches PHP.
func TestSendfileBesideAPublicDir(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "report.txt"), []byte("report"), 0o644); err != nil {
		t.Fatal(err)
	}
	php := &seenPHP{fakePHP: fakePHP{header: http.Header{"X-Sendfile": {filepath.Join(dir, "report.txt")}}}}
	h := declared(t, Declaration{
		Routes:    []Route{{ID: 1, Method: "GET", Path: "/download"}},
		PublicDir: t.TempDir(),
		Sendfile:  []SentDir{{Dir: dir}},
	}, php)
	req := httptest.NewRequest("GET", "/download", nil)
	req.Header.Set("X-Sendfile-Type", "X-Accel-Redirect")
	req.Header.Set("X-Accel-Mapping", "/=/x/")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Body.String() != "report" || w.Header().Get("X-Sendfile") != "" {
		t.Errorf("answer %q with headers %v, want the file and no name", w.Body, w.Header())
	}
	if bytes.Contains(php.event, []byte("X-Accel-Redirect")) || bytes.Contains(php.event, []byte("X-Accel-Mapping")) {
		t.Errorf("PHP got the client's word on X-Sendfile: %q", php.event)
	}
}

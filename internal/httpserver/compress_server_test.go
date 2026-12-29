package httpserver

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cairophp/cairo/internal/wire"
)

// pagePHP answers every call with the page, and counts them.
type pagePHP struct {
	calls  atomic.Int64
	header http.Header
}

func (p *pagePHP) DispatchLent(context.Context, wire.Event) ([]byte, []byte, wire.Lent, error) {
	p.calls.Add(1)
	return wire.AppendHeader(wire.AppendInt(nil, 200), p.header), []byte(page), nil, nil
}

// compressedServer is the handler of a declaration that compresses: the
// files of dir under /assets/ and as its document root, a route that PHP
// answers and one whose answer is kept.
func compressedServer(t *testing.T, dir string, php Dispatcher) http.Handler {
	t.Helper()
	decl := Declaration{
		Routes:    []Route{{ID: 1, Method: "GET", Path: "/page"}, {ID: 2, Method: "GET", Path: "/kept", Cache: &RouteCache{TTL: 60, Vary: []string{"Accept-Language"}}}},
		Static:    []StaticPath{{Prefix: "assets", Dir: dir}},
		Sendfile:  []SentDir{{Dir: dir}},
		PublicDir: dir,
		Compress:  &Compression{MinBytes: 512},
	}
	if err := decl.Compress.validate(); err != nil {
		t.Fatal(err)
	}
	h, err := decl.handler(php, slog.New(slog.DiscardHandler), nil, newIntake(defaultInputs, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func filesToServe(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{"app.css": page, "logo.png": "\x89PNG\r\n\x1a\n" + page} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestFilesLeaveCompressed(t *testing.T) {
	h := compressedServer(t, filesToServe(t), &pagePHP{})
	for _, path := range []string{"/assets/app.css", "/app.css"} {
		res := serve(h, get(path, "Accept-Encoding", "zstd, gzip"))
		if res.Header.Get("Content-Encoding") != "zstd" || res.Header.Get("Accept-Ranges") != "" || plain(t, res) != page {
			t.Errorf("%s: head %v", path, res.Header)
		}
		res = serve(h, get(path, "Accept-Encoding", "zstd", "Range", "bytes=0-9"))
		if body, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusPartialContent || string(body) != page[:10] {
			t.Errorf("%s: a range: %d %q", path, res.StatusCode, body)
		}
		res = serve(h, get(path))
		if res.Header.Get("Content-Encoding") != "" || res.Header.Get("Accept-Ranges") != "bytes" || res.Header.Get("Content-Length") != strconv.Itoa(len(page)) {
			t.Errorf("%s as it is: head %v", path, res.Header)
		}
	}
	res := serve(h, get("/assets/logo.png", "Accept-Encoding", "zstd"))
	if res.Header.Get("Content-Encoding") != "" || res.Header.Get("Content-Type") != "image/png" {
		t.Errorf("an image: head %v", res.Header)
	}
}

// The file an answer names (X-Sendfile) is sent below the compression, so
// it leaves as a file of static() does.
func TestASentFileLeavesCompressed(t *testing.T) {
	dir := filesToServe(t)
	h := compressedServer(t, dir, &pagePHP{header: http.Header{"X-Sendfile": {filepath.Join(dir, "app.css")}}})
	res := serve(h, get("/page", "Accept-Encoding", "gzip"))
	if res.Header.Get("Content-Encoding") != "gzip" || res.Header.Get("Content-Type") != "text/css; charset=utf-8" || plain(t, res) != page {
		t.Errorf("head %v", res.Header)
	}
}

// PHP's answer has no Content-Length of its own: Go knows the body is whole
// and sends the length of what it compressed.
func TestPHPsAnswerLeavesCompressed(t *testing.T) {
	h := compressedServer(t, t.TempDir(), &pagePHP{header: http.Header{"Content-Type": {"text/html"}, "Etag": {`W/"v1"`}}})
	res := serve(h, get("/page", "Accept-Encoding", "zstd"))
	raw, _ := io.ReadAll(res.Body)
	if h := res.Header; h.Get("Content-Encoding") != "zstd" || h.Get("Content-Length") != strconv.Itoa(len(raw)) || h.Get("Etag") != `W/"v1"` {
		t.Errorf("%d bytes, head %v", len(raw), res.Header)
	}
}

// The route's name is set on the request by the router, below the
// compression, and read above it (the metrics, the traces).
func TestTheRouteIsStillNamed(t *testing.T) {
	c, err := newCompressor(&Compression{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /users/{id}", html(page))
	req := get("/users/7", "Accept-Encoding", "zstd")
	if serve(c.handler(mux), req); req.Pattern != "GET /users/{id}" {
		t.Errorf("the route above the compression: %q", req.Pattern)
	}
}

// A kept answer is compressed once for each encoding, the smallest a client
// takes, and the answer that is kept stays what PHP made.
func TestAKeptAnswerIsCompressedOnce(t *testing.T) {
	php := &pagePHP{header: http.Header{"Content-Type": {"text/html"}, "Etag": {`"v1"`}, "Vary": {"Accept-Language"}}}
	h := compressedServer(t, t.TempDir(), php)
	serve(h, get("/kept")) // kept from here on: the requests below find it
	var wg sync.WaitGroup
	for i := range 60 {
		accept := []string{"zstd, br, gzip", "zstd, gzip", "gzip", ""}[i%4]
		want := []string{"br", "zstd", "gzip", ""}[i%4]
		wg.Go(func() {
			res := serve(h, get("/kept", "Accept-Encoding", accept))
			raw, _ := io.ReadAll(res.Body)
			etag := `"v1"`
			if want != "" {
				etag = `"v1-` + want + `"`
			}
			if h := res.Header; h.Get("Content-Encoding") != want || h.Get("Etag") != etag || h.Get("Content-Length") != strconv.Itoa(len(raw)) {
				t.Errorf("Accept-Encoding %q: %d bytes, head %v", accept, len(raw), res.Header)
			}
			if got := res.Header.Values("Vary"); len(got) != 2 || got[0] != "Accept-Language" || got[1] != "Accept-Encoding" {
				t.Errorf("Accept-Encoding %q: Vary %q", accept, got)
			}
		})
	}
	wg.Wait()
	if n := php.calls.Load(); n != 1 {
		t.Errorf("PHP ran %d times", n)
	}
}

// An answer that the cache does not keep is compressed for its one request,
// as the answer of any route is: Brotli is for what is compressed once.
func TestAnAnswerThatIsNotKeptIsCompressedForItsRequest(t *testing.T) {
	php := &pagePHP{header: http.Header{"Content-Type": {"text/html"}, "Set-Cookie": {"session=1"}}}
	h := compressedServer(t, t.TempDir(), php)
	for range 2 {
		res := serve(h, get("/kept", "Accept-Encoding", "zstd, br, gzip"))
		if got := res.Header.Get("Content-Encoding"); got != "zstd" || plain(t, res) != page {
			t.Errorf("Content-Encoding %q, want zstd", got)
		}
	}
	if n := php.calls.Load(); n != 2 {
		t.Errorf("PHP ran %d times for 2 requests", n)
	}
}

// What is kept of an answer counts against the cache's size.
func TestKeptEncodingsAreCounted(t *testing.T) {
	c, err := newCompressor(&Compression{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	cache := newResponseCache(cacheMaxBytes)
	php := &pagePHP{header: http.Header{"Content-Type": {"text/html"}}}
	h := routeHandler(Route{ID: 1, Method: "GET", Path: "/", Cache: &RouteCache{TTL: 60}}, php, cache, slog.Default(), served{comp: c})
	serve(h, get("/"))
	before := cache.bytes
	sent := 0
	for i, accept := range []string{"br", "zstd", "gzip", "br", "zstd", "gzip"} {
		raw, _ := io.ReadAll(serve(h, get("/", "Accept-Encoding", accept)).Body)
		if i < 3 {
			sent += len(raw)
		}
	}
	if got := cache.bytes - before; got != sent || sent == 0 {
		t.Errorf("the cache grew by %d bytes for %d kept", got, sent)
	}
	small := newResponseCache(before + 10)
	h = routeHandler(Route{ID: 1, Method: "GET", Path: "/", Cache: &RouteCache{TTL: 60}}, php, small, slog.Default(), served{comp: c})
	serve(h, get("/"))
	if res := serve(h, get("/", "Accept-Encoding", "gzip")); res.Header.Get("Content-Encoding") != "gzip" || plain(t, res) != page {
		t.Errorf("the answer that no longer fits: head %v", res.Header)
	}
	if small.bytes != 0 || len(small.entries) != 0 {
		t.Errorf("a cache of %d bytes holds %d", before+10, small.bytes)
	}
}

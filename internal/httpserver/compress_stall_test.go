package httpserver

import (
	"context"
	"encoding/hex"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/cairophp/cairo/internal/wire"
)

// What a server that compresses writes to a client that takes nothing: the
// time one write has bounds it as it does without compression (stall_test.go),
// whichever way the body leaves.

// noise is n bytes of text that no encoder makes much shorter (gzip at its
// fastest takes off 6%, zstd nothing), so a large one is still large when
// it leaves.
func noise(n int) []byte {
	raw := make([]byte, n/2)
	_, _ = rand.NewChaCha8([32]byte{}).Read(raw)
	return hex.AppendEncode(make([]byte, 0, n), raw)
}

// more than a connection holds for a client that reads nothing, compressed too
const stalledBody = 48 << 20

const takesZstd = "GET / HTTP/1.1\r\nHost: x\r\nAccept-Encoding: zstd\r\n\r\n"

// what a kept body is compressed with here: zstd keeps none of noise
const takesGzip = "GET / HTTP/1.1\r\nHost: x\r\nAccept-Encoding: gzip\r\n\r\n"

// textPHP is phpFunc for a body that is text, which a server compresses.
type textPHP func(ctx context.Context) (body []byte, release func())

func (f textPHP) DispatchLent(ctx context.Context, _ wire.Event) ([]byte, []byte, func(), error) {
	body, release := f(ctx)
	return wire.AppendHeader(wire.AppendInt(nil, 200), http.Header{"Content-Type": {"text/plain"}}), body, release, nil
}

// serveCompressed is serveRoute on a server that compresses and has no
// write timeout: next is given the server's settings for its routes.
func serveCompressed(t *testing.T, next func(served) http.Handler) (addr string, returned <-chan struct{}) {
	t.Helper()
	srv := served{stall: testStall, paced: true}
	comp, err := newCompressor(&Compression{}, srv.pace())
	if err != nil {
		t.Fatal(err)
	}
	srv.comp = comp
	h := comp.handler(next(srv))
	done := make(chan struct{}, 16)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer func() { done <- struct{}{} }()
		h.ServeHTTP(w, req)
	}))
	t.Cleanup(ts.Close)
	return ts.Listener.Addr().String(), done
}

func route(php Dispatcher, cache *responseCache) func(served) http.Handler {
	r := Route{ID: 1, Method: "GET", Path: "/"}
	if cache != nil {
		r.Cache = &RouteCache{TTL: 60}
	}
	return func(srv served) http.Handler {
		return routeHandler(r, php, cache, slog.New(slog.DiscardHandler), srv)
	}
}

func TestCompressedAnswerToAClientThatDoesNotRead(t *testing.T) {
	body := noise(stalledBody)
	released := make(chan struct{})
	php := textPHP(func(context.Context) ([]byte, func()) { return body, func() { close(released) } })
	addr, returned := serveCompressed(t, route(php, nil))
	request(t, addr, takesZstd)
	soon(t, "the body to be released", released)
	soon(t, "the handler in Go to return", returned)
}

func TestKeptCompressedAnswerToAClientThatDoesNotRead(t *testing.T) {
	body := noise(stalledBody)
	php := textPHP(func(context.Context) ([]byte, func()) { return body, nil })
	addr, returned := serveCompressed(t, route(php, newResponseCache(cacheMaxBytes)))
	request(t, addr, takesGzip)
	soon(t, "the handler in Go to return", returned)
}

func TestCompressedStreamToAClientThatDoesNotRead(t *testing.T) {
	piece := noise(stallPiece)
	sends := make(chan error, 1)
	php := phpFunc(func(ctx context.Context) ([]byte, func()) {
		id, err := OpenStream(ctx, 200, map[string][]string{"Content-Type": {"text/plain"}})
		for err == nil {
			err = Send(ctx, id, piece)
		}
		sends <- err
		return nil, nil
	})
	addr, returned := serveCompressed(t, route(php, nil))
	request(t, addr, takesZstd)
	if err := soon(t, "the handler's send to fail", sends); err == nil {
		t.Error("the send to a client that does not read ended well")
	}
	soon(t, "the handler in Go to return", returned)
}

// files serves the one file body, at /big.txt.
func files(t *testing.T, body []byte) func(served) http.Handler {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := publicFiles(dir, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	return func(served) http.Handler { return h }
}

// A file that leaves compressed holds an encoder, which a file that is
// sent as it is does not: its pieces have the time of one write each.
func TestCompressedFileToAClientThatDoesNotRead(t *testing.T) {
	addr, returned := serveCompressed(t, files(t, noise(stalledBody)))
	request(t, addr, "GET /big.txt HTTP/1.1\r\nHost: x\r\nAccept-Encoding: zstd\r\n\r\n")
	soon(t, "the handler in Go to return", returned)
}

// A client that reads gets all of a large answer, compressed, however many
// pieces it was written in: made for its request, kept, and a file.
func TestLargeCompressedAnswerToAClientThatReads(t *testing.T) {
	body := noise(5<<20 + 18)
	php := textPHP(func(context.Context) ([]byte, func()) { return body, nil })
	for _, c := range []struct {
		name, path string
		next       func(served) http.Handler
	}{
		{"an answer", "/", route(php, nil)},
		{"a kept answer", "/", route(php, newResponseCache(cacheMaxBytes))},
		{"a file", "/big.txt", files(t, body)},
	} {
		addr, _ := serveCompressed(t, c.next)
		for _, enc := range []string{"zstd", "gzip", ""} {
			req, _ := http.NewRequest("GET", "http://"+addr+c.path, nil)
			req.Header.Set("Accept-Encoding", enc) // set by hand, so the client leaves the body as it came
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			got := plain(t, res)
			res.Body.Close()
			if res.Header.Get("Content-Encoding") != enc || got != string(body) {
				t.Errorf("%s for a client that takes %q: Content-Encoding %q, %d of %d bytes", c.name, enc, res.Header.Get("Content-Encoding"), len(got), len(body))
			}
		}
	}
}

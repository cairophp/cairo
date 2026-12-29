package httpserver

import (
	"context"
	"encoding/hex"
	"log/slog"
	"math/rand/v2"
	"net"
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
	raw := make([]byte, (n+1)/2)
	_, _ = rand.NewChaCha8([32]byte{}).Read(raw)
	return hex.AppendEncode(make([]byte, 0, n+1), raw)[:n]
}

// textPHP is phpFunc for a body that is text, which a server compresses.
type textPHP func(ctx context.Context) (body []byte, release func())

func (f textPHP) DispatchLent(ctx context.Context, _ wire.Event) ([]byte, []byte, wire.Lent, error) {
	body, release := f(ctx)
	return wire.AppendHeader(wire.AppendInt(nil, 200), http.Header{"Content-Type": {"text/plain"}}), body, &loan{body, release}, nil
}

// smallBuffers gives each connection a send buffer of a few kilobytes, so
// that a megabyte is more than a client that reads nothing has room for.
type smallBuffers struct{ net.Listener }

func (l smallBuffers) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil {
		_ = conn.(*net.TCPConn).SetWriteBuffer(4 << 10)
	}
	return conn, err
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
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer func() { done <- struct{}{} }()
		h.ServeHTTP(w, req)
	}))
	ts.Listener = smallBuffers{ts.Listener}
	startAsNew(ts)
	t.Cleanup(ts.Close)
	return ts.Listener.Addr().String(), done
}

// route is a route that php answers, kept by cache when there is one.
func route(php Dispatcher, cache *responseCache) func(served) http.Handler {
	r := Route{ID: 1, Method: "GET", Path: "/"}
	if cache != nil {
		r.Cache = &RouteCache{TTL: 60}
	}
	return func(srv served) http.Handler {
		return routeHandler(r, php, cache, slog.New(slog.DiscardHandler), srv)
	}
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

// Each way an answer leaves a server that compresses, to a client that
// reads nothing of it: the handler in Go returns, and the body that PHP
// lent is released.
func TestCompressedAnswerToAClientThatDoesNotRead(t *testing.T) {
	for _, c := range []struct {
		name   string
		size   int
		header string // of the request
		kept   bool
	}{
		{"compressed in one piece", 3 << 20, "Accept-Encoding: gzip\r\n", false},
		{"compressed as it is written", wholeMax + 1<<20, "Accept-Encoding: zstd\r\n", false},
		{"as it is, for a client that takes no encoding", 3 << 20, "", false},
		{"as it is, for a request of a range", 3 << 20, "Accept-Encoding: gzip\r\nRange: bytes=0-\r\n", false},
		{"kept, compressed once", cacheMaxEntry, "Accept-Encoding: gzip\r\n", true},
		{"kept, as it is", cacheMaxEntry, "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := noise(c.size)
			released := make(chan struct{})
			php := textPHP(func(context.Context) ([]byte, func()) { return body, func() { close(released) } })
			var cache *responseCache
			if c.kept {
				cache = newResponseCache(cacheMaxBytes)
			}
			addr, returned := serveCompressed(t, route(php, cache))
			request(t, addr, "GET / HTTP/1.1\r\nHost: x\r\n"+c.header+"\r\n")
			soon(t, "the body to be released", released)
			soon(t, "the handler in Go to return", returned)
		})
	}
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
	request(t, addr, "GET / HTTP/1.1\r\nHost: x\r\nAccept-Encoding: zstd\r\n\r\n")
	if err := soon(t, "the handler's send to fail", sends); err == nil {
		t.Error("the send to a client that does not read ended well")
	}
	soon(t, "the handler in Go to return", returned)
}

// A file that leaves compressed holds an encoder, which a file that is
// sent as it is does not: its pieces have the time of one write each.
func TestCompressedFileToAClientThatDoesNotRead(t *testing.T) {
	addr, returned := serveCompressed(t, files(t, noise(3<<20)))
	request(t, addr, "GET /big.txt HTTP/1.1\r\nHost: x\r\nAccept-Encoding: zstd\r\n\r\n")
	soon(t, "the handler in Go to return", returned)
}

// A client that reads gets all of a large answer, however many pieces it
// was written in: made for its request, kept, and a file.
func TestLargeCompressedAnswerToAClientThatReads(t *testing.T) {
	answer := func(body []byte, cache *responseCache) func(served) http.Handler {
		return route(textPHP(func(context.Context) ([]byte, func()) { return body, nil }), cache)
	}
	large, kept := noise(wholeMax+1<<20+17), noise(cacheMaxEntry)
	for _, c := range []struct {
		name, path string
		body       []byte
		next       func(served) http.Handler
	}{
		{"an answer compressed in one piece", "/", kept, answer(kept, nil)},
		{"an answer compressed as it is written", "/", large, answer(large, nil)},
		{"a kept answer", "/", kept, answer(kept, newResponseCache(cacheMaxBytes))},
		{"a file", "/big.txt", large, files(t, large)},
	} {
		addr, _ := serveCompressed(t, c.next)
		for _, enc := range []string{"gzip", "zstd", ""} {
			req, _ := http.NewRequest("GET", "http://"+addr+c.path, nil)
			req.Header.Set("Accept-Encoding", enc) // set by hand, so the client leaves the body as it came
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			got := plain(t, res)
			res.Body.Close()
			// zstd makes noise no shorter, so a body it compressed in one piece leaves as it is.
			if e := res.Header.Get("Content-Encoding"); (e != enc && e != "") || got != string(c.body) {
				t.Errorf("%s for a client that takes %q: Content-Encoding %q, %d of %d bytes", c.name, enc, e, len(got), len(c.body))
			}
		}
	}
}

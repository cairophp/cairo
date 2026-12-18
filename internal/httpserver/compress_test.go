package httpserver

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"strconv"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
)

// page is a body worth compressing.
var page = strings.Repeat("<p>The quick brown fox jumps over the lazy dog.</p>\n", 200)

func compressing(t *testing.T, c Compression, next http.HandlerFunc) http.Handler {
	t.Helper()
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	comp, err := newCompressor(&c, 0)
	if err != nil {
		t.Fatal(err)
	}
	return comp.handler(next)
}

// decoder reads what the encoding named name wrote.
func decoder(t *testing.T, name string, r io.Reader) io.Reader {
	t.Helper()
	switch name {
	case "zstd":
		d, err := zstd.NewReader(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	case "br":
		return brotli.NewReader(r)
	case "gzip":
		d, err := gzip.NewReader(r)
		if err != nil {
			t.Fatal(err)
		}
		return d
	case "":
		return r
	}
	t.Fatalf("Content-Encoding %q", name)
	return nil
}

// plain is the body of res as its handler wrote it.
func plain(t *testing.T, res *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(decoder(t, res.Header.Get("Content-Encoding"), res.Body))
	if err != nil {
		t.Fatalf("%s body: %v", res.Header.Get("Content-Encoding"), err)
	}
	return string(b)
}

func serve(h http.Handler, req *http.Request) *http.Response {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Result()
}

// html answers as PHP's answers do: the whole body in one write, with its length.
func html(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("Etag", `"v1"`)
		w.Header().Set("Accept-Ranges", "bytes")
		_, _ = io.WriteString(w, body)
	}
}

func TestAnAnswerLeavesInTheClientsEncoding(t *testing.T) {
	h := compressing(t, Compression{Encodings: []string{"zstd", "br", "gzip"}, MinBytes: 512}, html(page))
	for _, name := range []string{"zstd", "br", "gzip"} {
		res := serve(h, get("/", "Accept-Encoding", name))
		raw, _ := io.ReadAll(res.Body)
		if got := res.Header.Get("Content-Encoding"); got != name {
			t.Fatalf("%s: Content-Encoding %q", name, got)
		}
		if len(raw) >= len(page) || res.Header.Get("Content-Length") != strconv.Itoa(len(raw)) {
			t.Errorf("%s: %d bytes of %d, Content-Length %q", name, len(raw), len(page), res.Header.Get("Content-Length"))
		}
		res.Body = io.NopCloser(bytes.NewReader(raw))
		if plain(t, res) != page {
			t.Errorf("%s: the body is not the page", name)
		}
		if got := res.Header.Get("Etag"); got != `"v1-`+name+`"` {
			t.Errorf("%s: ETag %s", name, got)
		}
		if res.Header.Get("Vary") != "Accept-Encoding" || res.Header.Get("Accept-Ranges") != "" {
			t.Errorf("%s: head %v", name, res.Header)
		}
	}
	res := serve(h, get("/"))
	if res.Header.Get("Content-Encoding") != "" || plain(t, res) != page {
		t.Errorf("a client that named no encoding got %q", res.Header.Get("Content-Encoding"))
	}
	if h := res.Header; h.Get("Vary") != "Accept-Encoding" || h.Get("Etag") != `"v1"` || h.Get("Accept-Ranges") != "bytes" {
		t.Errorf("its head: %v", h)
	}
}

func TestWhatLeavesAsItIs(t *testing.T) {
	answer := func(status int, body string, header ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			for i := 0; i+1 < len(header); i += 2 {
				w.Header().Set(header[i], header[i+1])
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	for name, tc := range map[string]struct {
		next http.HandlerFunc
		req  *http.Request
	}{
		"a short body":            {next: html(page[:500])},
		"a short body, no length": {next: answer(200, page[:500], "Content-Type", "text/html")},
		"an image":                {next: answer(200, page, "Content-Type", "image/png")},
		"server-sent events":      {next: answer(200, page, "Content-Type", "text/event-stream")},
		"an encoded body":         {next: answer(200, page, "Content-Type", "text/html", "Content-Encoding", "identity")},
		"no-transform":            {next: answer(200, page, "Content-Type", "text/html", "Cache-Control", "public, No-Transform")},
		"a part of a body":        {next: answer(206, page, "Content-Type", "text/html", "Content-Range", "bytes 0-9/10")},
		"no body":                 {next: answer(204, "", "Content-Type", "text/html")},
		"a Range request":         {next: html(page), req: get("/", "Range", "bytes=0-9")},
		"an upgrade":              {next: html(page), req: get("/", "Upgrade", "websocket")},
		"a client that refuses":   {next: html(page), req: get("/", "Accept-Encoding", "zstd;q=0, gzip;q=0")},
	} {
		req := tc.req
		if req == nil {
			req = get("/")
		}
		if req.Header.Get("Accept-Encoding") == "" {
			req.Header.Set("Accept-Encoding", "zstd, gzip")
		}
		want := serve(tc.next, req.Clone(req.Context()))
		wantBody, _ := io.ReadAll(want.Body)
		res := serve(compressing(t, Compression{MinBytes: 512}, tc.next), req)
		body, _ := io.ReadAll(res.Body)
		if res.Header.Get("Content-Encoding") != want.Header.Get("Content-Encoding") || !bytes.Equal(body, wantBody) || res.StatusCode != want.StatusCode {
			t.Errorf("%s: %d, Content-Encoding %q, %d bytes", name, res.StatusCode, res.Header.Get("Content-Encoding"), len(body))
		}
		if res.Header.Get("Content-Length") != want.Header.Get("Content-Length") {
			t.Errorf("%s: Content-Length %q, want %q", name, res.Header.Get("Content-Length"), want.Header.Get("Content-Length"))
		}
	}
}

// What an answer without a length writes first is all there is to judge it
// by: it leaves as a stream, and a type that was not named is found from it.
func TestAnAnswerWithoutLengthIsStreamed(t *testing.T) {
	h := compressing(t, Compression{}, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<!DOCTYPE html>"+page[:2000])
		_, _ = io.WriteString(w, page[2000:])
	})
	res := serve(h, get("/", "Accept-Encoding", "gzip"))
	if h := res.Header; h.Get("Content-Encoding") != "gzip" || h.Get("Content-Length") != "" || !strings.HasPrefix(h.Get("Content-Type"), "text/html") {
		t.Fatalf("head: %v", res.Header)
	}
	if plain(t, res) != "<!DOCTYPE html>"+page {
		t.Error("the body is not what was written")
	}
}

// Each flush ends a piece the client can read before the next is written.
func TestAStreamArrivesPieceByPiece(t *testing.T) {
	for _, name := range []string{"zstd", "gzip"} {
		read := make(chan struct{})
		srv := httptest.NewServer(compressing(t, Compression{}, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson+json")
			w.(http.Flusher).Flush()
			for _, piece := range []string{"{\"n\":1}\n", "{\"n\":2}\n"} {
				_, _ = io.WriteString(w, piece)
				if err := http.NewResponseController(w).Flush(); err != nil {
					t.Errorf("flush: %v", err)
				}
				<-read
			}
		}))
		req, _ := http.NewRequest("GET", srv.URL, nil)
		req.Header.Set("Accept-Encoding", name)
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.Header.Get("Content-Encoding") != name {
			t.Fatalf("%s: Content-Encoding %q", name, res.Header.Get("Content-Encoding"))
		}
		body, piece := decoder(t, name, res.Body), make([]byte, 8)
		for n := 1; n <= 2; n++ {
			if _, err := io.ReadFull(body, piece); err != nil || string(piece) != "{\"n\":"+strconv.Itoa(n)+"}\n" {
				t.Fatalf("%s: piece %d: %q, %v", name, n, piece, err)
			}
			read <- struct{}{}
		}
		if rest, err := io.ReadAll(body); err != nil || len(rest) != 0 {
			t.Errorf("%s: the end: %q, %v", name, rest, err)
		}
		res.Body.Close()
		srv.Close()
	}
}

// A handler that fails in the middle of its stream leaves a body that does
// not end: the client must not take it for whole.
func TestAFailedStreamIsCut(t *testing.T) {
	h := compressing(t, Compression{}, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, page)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	w := httptest.NewRecorder()
	func() {
		defer func() {
			if recover() != http.ErrAbortHandler {
				t.Error("the handler's panic did not pass")
			}
		}()
		h.ServeHTTP(w, get("/", "Accept-Encoding", "gzip"))
	}()
	got, err := io.ReadAll(decoder(t, "gzip", w.Result().Body))
	if string(got) != page || err != io.ErrUnexpectedEOF {
		t.Errorf("%d bytes of %d, then %v, want the stream cut", len(got), len(page), err)
	}
}

func TestEarlyHintsPassBeforeTheAnswer(t *testing.T) {
	srv := httptest.NewServer(compressing(t, Compression{}, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Link", "</app.css>; rel=preload")
		w.WriteHeader(http.StatusEarlyHints)
		html(page)(w, nil)
	}))
	defer srv.Close()
	hints := 0
	trace := &httptrace.ClientTrace{Got1xxResponse: func(code int, _ textproto.MIMEHeader) error {
		if code == http.StatusEarlyHints {
			hints++
		}
		return nil
	}}
	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Accept-Encoding", "zstd")
	res, err := srv.Client().Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if hints != 1 || res.Header.Get("Content-Encoding") != "zstd" || plain(t, res) != page {
		t.Errorf("%d hints, then Content-Encoding %q", hints, res.Header.Get("Content-Encoding"))
	}
}

// A validator comes back with the encoding's name, which PHP never gave it.
func TestANotModifiedAnswer(t *testing.T) {
	h := compressing(t, Compression{}, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.Header().Set("Etag", `"v1"`)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		html(page)(w, r)
	})
	first := serve(h, get("/", "Accept-Encoding", "zstd"))
	res := serve(h, get("/", "Accept-Encoding", "zstd", "If-None-Match", first.Header.Get("Etag")))
	if res.StatusCode != http.StatusNotModified || res.Header.Get("Vary") != "Accept-Encoding" || res.Header.Get("Content-Encoding") != "" {
		t.Errorf("%d %v", res.StatusCode, res.Header)
	}
}

// A HEAD request is answered with the head its GET would have, as far as it
// is known without the body: the encoding, and no length.
func TestTheHeadOfACompressedAnswer(t *testing.T) {
	h := compressing(t, Compression{}, html(page))
	req := httptest.NewRequest("HEAD", "/", nil)
	req.Header.Set("Accept-Encoding", "zstd")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if h := w.Header(); h.Get("Content-Encoding") != "zstd" || h.Get("Etag") != `"v1-zstd"` || h.Get("Vary") != "Accept-Encoding" || h.Get("Content-Length") != "" {
		t.Errorf("head %v", h)
	}
	if w.Body.String() != page { // which net/http does not send
		t.Errorf("an encoder was opened for a body nobody reads: %d bytes", w.Body.Len())
	}
}

// A redirect has a head and no body.
func TestAnAnswerWithNoBody(t *testing.T) {
	h := compressing(t, Compression{}, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/there", http.StatusFound)
	})
	res := serve(h, httptest.NewRequest("POST", "/", nil))
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/there" {
		t.Errorf("%d %v", res.StatusCode, res.Header)
	}
}

func TestCompressDeclarations(t *testing.T) {
	for name, c := range map[string]Compression{
		"an unknown encoding": {Encodings: []string{"deflate"}},
		"an encoding twice":   {Encodings: []string{"gzip", "gzip"}},
		"a negative minimum":  {MinBytes: -1},
		"a type with no /":    {Types: []string{"html"}},
		"two stars":           {Types: []string{"*/*"}},
		"a parameter":         {Types: []string{"text/html; charset=utf-8"}},
		"a level too high":    {Levels: map[string]int{"gzip": 10}},
		"a level too low":     {Levels: map[string]int{"zstd": 0}},
		"an unknown level":    {Levels: map[string]int{"deflate": 1}},
	} {
		if err := c.validate(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	ok := Compression{Encodings: []string{"br", "zstd"}, Types: []string{"text/*", "application/*+json", "image/svg+xml"}, Levels: map[string]int{"zstd": 19, "br": 11}}
	if err := ok.validate(); err != nil {
		t.Fatal(err)
	}
	comp, err := newCompressor(&ok, 0)
	if err != nil {
		t.Fatal(err)
	}
	for ct, want := range map[string]bool{
		"text/html": true, "Text/HTML; charset=UTF-8": true, "application/problem+json": true,
		"image/svg+xml": true, "application/json": false, "image/png": false, "": false, "text/event-stream": false,
	} {
		if comp.compressible(ct) != want {
			t.Errorf("%q: compressible is %v", ct, !want)
		}
	}
	// The server's order between what a client weighs the same.
	if res := serve(comp.handler(html(page)), get("/", "Accept-Encoding", "gzip, zstd, br")); res.Header.Get("Content-Encoding") != "br" {
		t.Errorf("Content-Encoding %q, want the first that was declared", res.Header.Get("Content-Encoding"))
	}
}

// With SkipPrivate, a signed-in client's private answer leaves as it is,
// and everything else is compressed as without it.
func TestSkipPrivate(t *testing.T) {
	with := func(cacheControl string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", cacheControl)
			html(page)(w, r)
		}
	}
	for name, tc := range map[string]struct {
		skip       bool
		cache      string
		header     []string
		compressed bool
	}{
		"private, a cookie":          {skip: true, cache: "private, max-age=0", header: []string{"Cookie", "s=1"}},
		"no-store, credentials":      {skip: true, cache: "No-Store", header: []string{"Authorization", "Bearer x"}},
		"private, nobody signed in":  {skip: true, cache: "private", compressed: true},
		"public, a cookie":           {skip: true, cache: "public, max-age=60", header: []string{"Cookie", "s=1"}, compressed: true},
		"private, a cookie, not set": {cache: "private", header: []string{"Cookie", "s=1"}, compressed: true},
	} {
		h := compressing(t, Compression{SkipPrivate: tc.skip}, with(tc.cache))
		req := get("/", append([]string{"Accept-Encoding", "zstd"}, tc.header...)...)
		res := serve(h, req)
		if got := res.Header.Get("Content-Encoding") != ""; got != tc.compressed {
			t.Errorf("%s: compressed %v, want %v", name, got, tc.compressed)
		}
		if plain(t, res) != page {
			t.Errorf("%s: the body is not the page", name)
		}
	}
}

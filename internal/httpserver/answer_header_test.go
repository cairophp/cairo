package httpserver

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/cairophp/cairo/internal/wire"
)

// answerPHP answers every request with the same bytes.
type answerPHP []byte

func (p answerPHP) DispatchLent(context.Context, wire.Event) ([]byte, []byte, wire.Lent, error) {
	return p, []byte("hello"), nil, nil
}

// answered is what a client gets of PHP's answer meta on a route, behind a
// middleware that sets before.
func answered(t *testing.T, meta []byte, before http.Header, srv served, cached bool) *http.Response {
	t.Helper()
	r := Route{ID: 1, Method: "GET", Path: "/"}
	if cached {
		r.Cache = &RouteCache{TTL: 60}
	}
	h := routeHandler(r, answerPHP(meta), newResponseCache(cacheMaxBytes), slog.New(slog.DiscardHandler), srv)
	w := httptest.NewRecorder()
	for k, vs := range before {
		w.Header()[k] = append(make([]string, 0, 8), vs...) // room that an append could write into
	}
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	return w.Result()
}

// An answer's headers go straight to the request's, behind what a middleware
// has set there, and a route of the cache's, whose headers are kept first,
// answers the same.
func TestAnAnswersHeadersJoinTheRequests(t *testing.T) {
	meta := wire.AppendMap(wire.AppendInt(nil, 201), 3)
	for _, kv := range [][]string{{"vary", "Accept"}, {"set-cookie", "a=1", "b=2"}, {"x-a", "1"}} {
		meta = wire.AppendList(wire.AppendKey(meta, kv[0]), len(kv)-1)
		for _, v := range kv[1:] {
			meta = wire.AppendString(meta, v)
		}
	}
	was := string(meta)
	before := http.Header{"Vary": {"Origin"}, "X-Frame-Options": {"DENY"}}
	want := http.Header{"Vary": {"Origin", "Accept"}, "Set-Cookie": {"a=1", "b=2"}, "X-A": {"1"}, "X-Frame-Options": {"DENY"}}
	for _, cached := range []bool{false, true} {
		got := answered(t, meta, before, served{}, cached)
		if got.StatusCode != 201 || !reflect.DeepEqual(got.Header, want) {
			t.Errorf("cached %v: got %d %v, want %v", cached, got.StatusCode, got.Header, want)
		}
	}
	if string(meta) != was {
		t.Error("the answer's bytes were written to")
	}
}

// Of an answer that cannot be read, which would be a bug of Cairo's, the
// client gets a 500 and none of the headers that came before the fault.
func TestAMalformedAnswerLeavesNoHeaders(t *testing.T) {
	meta := wire.AppendHeader(wire.AppendInt(nil, 200), http.Header{"Set-Cookie": {"a=1"}})
	meta[10]++ // one header more than there is
	for _, cached := range []bool{false, true} {
		got := answered(t, meta, nil, served{}, cached)
		if got.StatusCode != http.StatusInternalServerError || got.Header["Set-Cookie"] != nil {
			t.Errorf("cached %v: got %d %v", cached, got.StatusCode, got.Header)
		}
	}
}

// PHP's own Content-Length stays the only one where a compressor is there,
// which sets the length of an answer that names none.
func TestACompressorKeepsPHPsContentLength(t *testing.T) {
	for want, h := range map[string]http.Header{"5": {}, "7": {"Content-Length": {"7"}}} {
		got := answered(t, wire.AppendHeader(wire.AppendInt(nil, 200), h), nil, served{comp: &compressor{}}, false)
		if want := []string{want}; !reflect.DeepEqual(got.Header["Content-Length"], want) {
			t.Errorf("PHP sent %v: got %v, want %v", h, got.Header["Content-Length"], want)
		}
	}
}

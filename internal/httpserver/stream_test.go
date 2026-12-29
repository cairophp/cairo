package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// PHP may still run when the handler of its request has returned: the
// client left. Nothing of it writes to the handler's ResponseWriter then.
func TestNoWriteAfterTheHandlerReturned(t *testing.T) {
	w := httptest.NewRecorder()
	ev := &event{Context: context.Background(), w: w, stops: &stopping{}}
	if err := Hint(ev, http.StatusEarlyHints, map[string][]string{"Link": {"</a.css>; rel=preload"}}); err != nil {
		t.Fatalf("a hint while the handler runs: %v", err)
	}
	if st := ev.end(&response{}); st != nil {
		t.Fatalf("a stream that nobody opened: %v", st)
	}
	if _, err := OpenStream(ev, 200, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("a stream opened after the handler returned: %v", err)
	}
	if err := Hint(ev, http.StatusEarlyHints, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("a hint was sent after the handler returned: %v", err)
	}
	if _, err := OpenStream(context.Background(), 200, nil); err == nil {
		t.Error("a stream opened for a context that is no request's")
	}

	ev = &event{Context: context.Background(), w: httptest.NewRecorder(), stops: &stopping{}}
	id, err := OpenStream(ev, 200, map[string][]string{"content-type": {"text/plain"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStream(ev, 200, nil); err == nil {
		t.Error("an answer began twice")
	}
	if queued, err := TrySend(id, []byte("piece")); !queued || err != nil {
		t.Errorf("a piece was not queued: %v, %v", queued, err)
	}
	ev.end(&response{}).finish(false)
	if got := ev.w.(*httptest.ResponseRecorder); got.Body.String() != "piece" || got.Header().Get("Content-Type") != "text/plain" {
		t.Errorf("the client got %q with %v", got.Body, got.Header())
	}
	if _, err := TrySend(id, []byte("late")); !errors.Is(err, ErrStreamClosed) {
		t.Errorf("a piece after the stream's end: %v", err)
	}
}

// Middleware sets headers of its own (the id of a request) before PHP
// answers. A streamed answer has them beside PHP's, as an answer in one
// piece does, and an informational answer takes none of them away.
func TestAStreamKeepsTheHeadersOfMiddleware(t *testing.T) {
	w := httptest.NewRecorder()
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Link", "</m>; rel=next")
	ev := &event{Context: context.Background(), w: w, stops: &stopping{}}
	if err := Hint(ev, http.StatusEarlyHints, map[string][]string{"link": {"</a.css>; rel=preload"}}); err != nil {
		t.Fatal(err)
	}
	if got := w.Header().Values("Link"); len(got) != 1 || got[0] != "</m>; rel=next" {
		t.Errorf("after a hint the answer has Link %q, want the middleware's", got)
	}
	if _, err := OpenStream(ev, 200, map[string][]string{"vary": {"Accept"}}); err != nil {
		t.Fatal(err)
	}
	ev.end(&response{}).finish(false)
	if got := w.Header().Values("Vary"); len(got) != 2 || got[0] != "Origin" || got[1] != "Accept" {
		t.Errorf("Vary %q, want the middleware's and PHP's", got)
	}
}

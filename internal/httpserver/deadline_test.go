package httpserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/middleware"
	"github.com/cairophp/cairo/internal/wire"
)

// watchingPHP notes what the engine would find of each request's deadline.
type watchingPHP struct {
	pending  bool
	parent   context.Context
	at       time.Time
	deadline time.Time
}

func (p *watchingPHP) DispatchLent(ctx context.Context, _ wire.Event) ([]byte, []byte, func(), error) {
	if u, ok := ctx.(interface {
		Pending() (context.Context, time.Time, bool)
	}); ok {
		p.parent, p.at, p.pending = u.Pending()
	}
	p.deadline, _ = ctx.Deadline()
	return wire.AppendHeader(wire.AppendInt(nil, 200), nil), []byte("ok"), nil, nil
}

// A request under Middleware::timeout() comes to the engine with its
// deadline and no timer: nothing on its way through the server asks its
// context whether it has ended, also with a value around it (the request id
// of a middleware declared after the timeout), a document root and
// compression before the route.
func TestTimeoutIsPendingAtTheEngine(t *testing.T) {
	php := &watchingPHP{}
	decl := Declaration{
		Routes:    []Route{{ID: 1, Method: "GET", Path: "/page"}},
		PublicDir: t.TempDir(),
		Compress:  &Compression{MinBytes: 512},
		Middleware: []middleware.Declaration{
			{Name: "timeout", Options: json.RawMessage(`{"seconds":30}`)},
			{Name: "request_id"},
		},
	}
	if err := decl.Compress.validate(); err != nil {
		t.Fatal(err)
	}
	h, _, err := decl.handler(php, slog.New(slog.DiscardHandler), nil, newIntake(defaultInputs, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	// A real connection: its request has net/http's own context.
	srv := httptest.NewServer(h)
	defer srv.Close()
	before := time.Now()
	res, err := http.Get(srv.URL + "/page")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	if !php.pending || php.parent == nil {
		t.Fatal("something asked the request's context before the engine had it: its timeout has a timer again")
	}
	if !php.at.Equal(php.deadline) || php.at.Before(before.Add(30*time.Second)) || php.at.After(time.Now().Add(30*time.Second)) {
		t.Fatalf("pending deadline %v, the context's %v", php.at, php.deadline)
	}
}

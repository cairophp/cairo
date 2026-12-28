package sapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/funcs"
)

// A Rust route that gave no response is answered by why: the request the
// http crate refused, the deadline that passed before the function had a
// place, the client that left. (A failure of the function's own is logged
// by the engine: test/native_rust_route_test.go has that one.)
func TestRustRouteFailed(t *testing.T) {
	late, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	gone, leave := context.WithCancel(context.Background())
	leave()
	cases := map[string]struct {
		ctx    context.Context
		kind   string
		status int // 0: nothing is written, and the connection is closed
	}{
		"a request the crate refuses": {context.Background(), funcs.Arguments, http.StatusBadRequest},
		"past the deadline":           {late, funcs.Failed, http.StatusGatewayTimeout},
		"the client left":             {gone, funcs.Failed, 0},
	}
	for name, c := range cases {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(c.ctx)
		var ended any
		func() {
			defer func() { ended = recover() }()
			rustRouteFailed(w, r, "test.route", &funcs.Failure{Kind: c.kind, Message: "why"})
		}()
		status := 0
		if w.Body.Len() > 0 {
			status = w.Code
		}
		if status != c.status || (ended == http.ErrAbortHandler) != (c.status == 0) {
			t.Errorf("%s: status %d and %v, want %d", name, status, ended, c.status)
		}
	}
}

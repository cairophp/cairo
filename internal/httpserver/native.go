package httpserver

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/cairophp/cairo/internal/funcs"
)

// A native route is answered by a handler compiled into the binary, in Go
// or in Rust, which server.php names with its language: no PHP runs for its
// requests. The language is checked against the handler's own, so a route
// never says Go where Rust answers, and a name the binary does not have
// stops the server before it listens.

func (r Route) isNative() bool { return r.Go != "" || r.Rust != "" }

// resolve finds the route's handler and refuses what does not fit it.
func (r *Route) resolve() error {
	lang, name, class := funcs.Go, r.Go, "GoRoute"
	switch {
	case r.Go != "" && r.Rust != "":
		return errors.New("names a Go and a Rust handler")
	case r.Rust != "":
		lang, name, class = funcs.Rust, r.Rust, "RustRoute"
	}
	switch {
	case r.Cache != nil:
		return errors.New("cache() is for a route that PHP answers: a native route caches its own answers")
	case r.StreamBody:
		return errors.New("streamBody() is for a route that PHP answers: a native route reads its body itself")
	}
	if !funcs.ValidName(name) {
		return fmt.Errorf("%s(%q): not a route name, which is lowercase words joined by dots", class, name)
	}
	found, ok := funcs.RouteNamed(name)
	if !ok {
		return fmt.Errorf("this binary has no %s route %s (cairo funcs lists them)", lang, name)
	}
	if found.Lang != lang {
		other := "GoRoute"
		if found.Lang == funcs.Rust {
			other = "RustRoute"
		}
		return fmt.Errorf("%s is a %s route, not a %s one: declare it with %s, not %s", name, found.Lang, lang, other, class)
	}
	r.native = &found
	return nil
}

// nativeHandler runs the route's handler with what every route has before
// its handler: path parameters that stay in their place, and php.ini's
// post_max_size on the body. A handler that reads the body as a stream is
// stopped there; for one that takes it whole the server reads it as it
// does for PHP (in), so the bodies in memory have the same bound, and the
// copy that such a handler makes of it counts as well (heldBody.Copy).
func nativeHandler(r Route, in *intake, log *slog.Logger) http.Handler {
	if in == nil {
		in = newIntake(defaultInputs, 0, 0)
	}
	names, single := paramNames(r.Path)
	h, label := r.native.Handler, string(r.native.Lang)+" route "+r.native.Name
	whole, limit := r.native.WholeBody, in.PostMaxSize
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if leavesItsPlace(req, names, single) {
			http.NotFound(w, req)
			return
		}
		switch {
		case whole:
			body, took, err := in.readBody(w, req)
			if err != nil {
				refuse(w, err)
				return
			}
			held := &heldBody{Reader: bytes.NewReader(body), b: body, budget: &in.bodies, took: took}
			defer held.Done()
			req.Body, req.ContentLength = held, int64(len(body))
		case limit > 0 && req.ContentLength > limit:
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		default:
			if limit > 0 {
				req.Body = http.MaxBytesReader(w, req.Body, limit)
			}
			req.Body = in.paced(w, req)
		}
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v) // net/http's way to abort a response on purpose
			}
			log.Error("native route panicked", "route", label, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
			// After the head has left this only appends: the client sees a
			// broken answer rather than a hang.
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}()
		h.ServeHTTP(w, req)
	})
}

// heldBody is a body that the server read whole, which it hands to the
// handler as it is (Bytes): a Rust route sends it on without a copy.
type heldBody struct {
	*bytes.Reader
	b      []byte
	budget *bodies
	took   int64 // from the budget: the body, and the copy its handler asked for
}

func (h *heldBody) Bytes() []byte { return h.b }
func (h *heldBody) Close() error  { return nil }

// Done gives back what the body took from the budget. The server calls it
// when the handler returns; a handler that bounds its calls calls it before
// it lets the next one in (a Rust route, before it leaves its place), so
// that the next call's copy finds the room this one had.
func (h *heldBody) Done() {
	h.budget.give(h.took)
	h.took = 0
}

// Copy takes room in the budget for the copy that the handler is about to
// make of the body, or answers the request and returns false. A Rust route
// asks once its call has a place, because its function gets a body of its
// own: a request that waits for a place holds its body once and is counted
// once. A body that the budget could never hold twice is too large (413),
// and one that finds the budget taken comes again (503).
func (h *heldBody) Copy(w http.ResponseWriter) bool {
	n := int64(len(h.b))
	switch {
	case h.took+n > h.budget.max:
		refuse(w, errBodyTooLarge)
	case !h.budget.take(n):
		refuse(w, errBodiesFull)
	default:
		h.took += n
		return true
	}
	return false
}

// Drop lets go of the server's own bytes, for a handler that has made its
// copy and reads the body no more: what Copy counted is then what there is.
func (h *heldBody) Drop() {
	h.b = nil
	h.Reset(nil)
}

// paced gives a body that a Go handler reads by itself the time a body has
// to arrive for PHP (bodyWait, where the server has no read timeout): a
// client that sends a byte a minute is cut, as it is on a PHP route. The
// deadline is taken off once the body has ended, because net/http reads on
// then to learn that the client left, and a deadline there would end the
// request while its handler works.
func (t *intake) paced(w http.ResponseWriter, req *http.Request) io.ReadCloser {
	if t.wait <= 0 || req.ContentLength == 0 {
		return req.Body
	}
	rc := http.NewResponseController(w)
	if rc.SetReadDeadline(time.Now().Add(t.wait)) != nil {
		return req.Body
	}
	return &pacedBody{ReadCloser: req.Body, rc: rc}
}

type pacedBody struct {
	io.ReadCloser
	rc   *http.ResponseController
	done bool
}

func (b *pacedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF && !b.done {
		b.done = true
		_ = b.rc.SetReadDeadline(time.Time{})
	}
	return n, err
}

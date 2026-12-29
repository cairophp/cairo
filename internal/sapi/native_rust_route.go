package sapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/funcs"
	"github.com/cairophp/cairo/internal/wire"
)

// A route of the Rust library (`route` in `module!`) answers an HTTP
// request with no PHP. It runs as a function that waits does (rustWait):
// on this goroutine's thread, under the request's context, among the
// places that bound such calls. The request crosses as a list in
// internal/wire's form and the response comes back as a map; route.rs of
// the crate reads and writes the other side.

// rustAnswer is a route's response as the crate writes it. A header's name
// and value come in turn.
type rustAnswer struct {
	Status  int      `json:"status"`
	Headers []string `json:"headers"`
	Body    []byte   `json:"body"`
}

var readAnswer = wire.DecoderOf[rustAnswer]()

// rustRoute is the handler of route i of the library. The HTTP server puts
// it inside what every route has (nativeHandler: a panic's 500) and, for a
// route that takes its body whole (WholeBody), has read the body within
// its limits: the read here finds it in memory.
func rustRoute(i int, name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(inRust{}) != nil {
			rustRouteFailed(w, r, name, &funcs.Failure{Kind: funcs.Reentrant})
			return
		}
		held, _ := r.Body.(serverBody)
		body, err := wholeBody(r, held)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		// The request is copied for the crate once it has a place: a
		// request that waits holds its body once, and the server's budget
		// for bodies counts the copy from here (Copy, which answers a
		// request that it has no room for).
		place, failed := rustPlace(r.Context())
		if failed != nil {
			rustRouteFailed(w, r, name, failed)
			return
		}
		// The body's room goes back before the place does: the next call's
		// copy finds what this one had.
		leave := func() {
			if held != nil {
				held.Done()
			}
			rustLeave(place)
		}
		if held != nil && !held.Copy(w) {
			leave()
			return
		}
		args, ok := rustRequest(r, body)
		if held != nil {
			held.Drop() // the crate reads its own copy out of args
		}
		if !ok {
			leave()
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		out, failed := rustUnder(r.Context(), i, int64(place)+1, args, nil)
		leave()
		if failed != nil {
			rustRouteFailed(w, r, name, failed)
			return
		}
		var answer rustAnswer
		if err := readAnswer.Unmarshal(out, &answer); err != nil || !answer.fits() {
			core.Logger().Error("a Rust route answered in a form Cairo cannot read", "route", "rust route "+name)
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		answer.write(w)
	})
}

// serverBody is a body that the HTTP server read whole for the route and
// counted against its budget for bodies: it hands the bytes over as they
// are (Bytes, not to be copied again), counts the copy that the crate gets
// (Copy), lets go of its own once that copy is made (Drop) and gives back
// what it counted when the call is over (Done).
type serverBody interface {
	Bytes() []byte
	Copy(http.ResponseWriter) bool
	Drop()
	Done()
}

// wholeBody is the body the server read, or what is left to read of a
// request that came another way.
func wholeBody(r *http.Request, held serverBody) ([]byte, error) {
	if held != nil {
		return held.Bytes(), nil
	}
	return io.ReadAll(r.Body)
}

// rustRequest is the request as the crate reads it: method, target,
// version, headers, path parameters, body. A path parameter that is not
// UTF-8 has no &str in Rust, and is refused.
func rustRequest(r *http.Request, body []byte) ([]byte, bool) {
	target := r.RequestURI
	if target == "" {
		target = r.URL.RequestURI()
	}
	b := make([]byte, 0, 256+len(body))
	b = wire.AppendList(b, 6)
	b = wire.AppendString(b, r.Method)
	b = wire.AppendString(b, target)
	b = wire.AppendInt(b, int64(r.ProtoMajor*10+r.ProtoMinor))
	n := 0
	for _, values := range r.Header {
		n += len(values)
	}
	host := r.Host != "" && r.Header.Get("Host") == ""
	if host {
		n++ // Go keeps Host out of the header map
	}
	b = wire.AppendList(b, 2*n)
	if host {
		b = wire.AppendString(wire.AppendString(b, "host"), r.Host)
	}
	for name, values := range r.Header {
		for _, v := range values {
			b = wire.AppendString(wire.AppendString(b, name), v)
		}
	}
	names := patternParams(r.Pattern)
	b = wire.AppendList(b, 2*len(names))
	for _, name := range names {
		v := r.PathValue(name)
		if !utf8.ValidString(v) {
			return nil, false
		}
		b = wire.AppendString(wire.AppendString(b, name), v)
	}
	return wire.AppendBytes(b, body), true
}

// The names of a pattern's wildcards, found once for each pattern: a
// route's pattern is one of a few that the declaration has.
var patternNames sync.Map // string to []string

func patternParams(pattern string) []string {
	if names, ok := patternNames.Load(pattern); ok {
		return names.([]string)
	}
	var names []string
	for rest := pattern; ; {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			break
		}
		end := strings.IndexByte(rest[open:], '}')
		if end < 0 {
			break
		}
		name := strings.TrimSuffix(rest[open+1:open+end], "...")
		if name != "$" && name != "" {
			names = append(names, name)
		}
		rest = rest[open+end+1:]
	}
	patternNames.Store(pattern, names)
	return names
}

// rustRouteFailed answers a call that gave no response. A request the
// http crate refuses is the client's (400). One whose context ended before
// the function answered (it waited for a place past the request's deadline)
// is answered as PHP's is, 504, and not at all when its client left.
// Anything else is logged and answered 500.
func rustRouteFailed(w http.ResponseWriter, r *http.Request, name string, failed *funcs.Failure) {
	switch err := r.Context().Err(); {
	case failed.Kind == funcs.Arguments:
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
	case errors.Is(err, context.DeadlineExceeded):
		http.Error(w, http.StatusText(http.StatusGatewayTimeout), http.StatusGatewayTimeout)
	case err != nil:
		panic(http.ErrAbortHandler) // the client left: nothing is sent, where a return would be a 200
	default:
		core.Logger().Error("a Rust route failed", "route", "rust route "+name, "kind", failed.Kind, "err", failed.Message)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
	}
}

// fits says whether the answer can be written: a final status, and each
// header with its value. The http crate made both, so only a crate of
// another form would miss.
func (a *rustAnswer) fits() bool {
	return a.Status >= 200 && a.Status <= 999 && len(a.Headers)%2 == 0
}

// write sends the answer. Its length is Go's to write: a handler's own
// Content-Length, which could be wrong, is left out, and so is how it is
// framed.
func (a *rustAnswer) write(w http.ResponseWriter) {
	h := w.Header()
	for i := 0; i < len(a.Headers); i += 2 {
		switch name := a.Headers[i]; name {
		case "content-length", "transfer-encoding", "connection":
		default:
			h[http.CanonicalHeaderKey(name)] = append(h[http.CanonicalHeaderKey(name)], a.Headers[i+1])
		}
	}
	w.WriteHeader(a.Status)
	_, _ = w.Write(a.Body)
}

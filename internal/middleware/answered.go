package middleware

import (
	"io"
	"net/http"
)

// Answered is a response that remembers what its request was answered
// with, for whoever tells of requests: the access log, the metrics and the
// traces.
type Answered struct {
	http.ResponseWriter
	status int
	bytes  int64
}

// statusClientLeft is what a request counts as that nobody answered,
// because its client left: nginx's number for it, which PHP answers with
// too (Http\Response for a Context\Canceled).
const statusClientLeft = 499

// Serve runs h and then tells the status that the request ended with, also
// when h panics: a handler ends an answer that it cannot complete so
// (http.ErrAbortHandler), and a panic that is a bug is answered outside of
// this (recoverHTTP).
func (a *Answered) Serve(h http.Handler, r *http.Request, tell func(status int)) {
	defer func() {
		v := recover()
		switch {
		case a.status != 0:
		case v == nil:
			a.status = http.StatusOK // net/http's, for a handler that wrote nothing
		case v == http.ErrAbortHandler:
			a.status = statusClientLeft
		default:
			a.status = http.StatusInternalServerError
		}
		tell(a.status)
		if v != nil {
			panic(v)
		}
	}()
	h.ServeHTTP(a, r)
}

func (a *Answered) WriteHeader(code int) {
	// A 1xx comes before the answer, but for the one that ends HTTP.
	if a.status == 0 && (code >= 200 || code == http.StatusSwitchingProtocols) {
		a.status = code
	}
	a.ResponseWriter.WriteHeader(code)
}

func (a *Answered) Write(b []byte) (int, error) {
	if a.status == 0 {
		a.status = http.StatusOK
	}
	n, err := a.ResponseWriter.Write(b)
	a.bytes += int64(n)
	return n, err
}

// ReadFrom keeps the server's own way to send a file (sendfile) in reach
// of io.Copy, which looks for it on the writer it is given.
func (a *Answered) ReadFrom(r io.Reader) (int64, error) {
	if a.status == 0 {
		a.status = http.StatusOK
	}
	n, err := io.Copy(a.ResponseWriter, r)
	a.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the server's writer.
func (a *Answered) Unwrap() http.ResponseWriter { return a.ResponseWriter }

package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
)

// How a request is answered that PHP did not answer.

// retryAfter is what a refused request's client is told to wait, in
// seconds: the queue is as long as App::maxQueueWait() right now, and a
// client that comes back at once only makes it longer.
const retryAfter = "1"

// overloaded reports whether err is the engine's refusal of a request that
// waited too long for a PHP thread (core.ErrOverloaded, which says so
// itself: this package does not import the core).
func overloaded(err error) bool {
	var o interface{ Overloaded() bool }
	return errors.As(err, &o) && o.Overloaded()
}

func writeError(w http.ResponseWriter, req *http.Request, err error, log *slog.Logger) {
	switch {
	case errors.Is(err, errBadResponse):
		log.Error("decode php response", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
	case errors.Is(err, context.DeadlineExceeded):
		http.Error(w, "gateway timeout", http.StatusGatewayTimeout)
	case overloaded(err):
		// It waited its longest for a PHP thread and was not run.
		w.Header().Set("Retry-After", retryAfter)
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	case req.Context().Err() == nil:
		// The PHP thread died with the request (a fatal error).
		http.Error(w, "internal server error", http.StatusInternalServerError)
	default:
		// The client went away. A handler that returns without a word has
		// net/http answer 200 with nothing in it, which somebody reads when
		// the connection is not at its end after all.
		panic(http.ErrAbortHandler)
	}
}

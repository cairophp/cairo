package grpcserver

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// unanswered is the status of a call that PHP did not answer. What went
// wrong inside the server is for its log: the client is told no more than
// an HTTP request's client is.
func unanswered(ctx context.Context, err error, method string, log *slog.Logger) error {
	var o interface{ Overloaded() bool }
	switch {
	case errors.As(err, &o) && o.Overloaded():
		// It waited its longest for a PHP thread and was not run
		// (core.ErrOverloaded).
		return status.Error(codes.Unavailable, "the server is overloaded")
	case ctx.Err() == nil:
		// The PHP thread died with the call (a fatal error).
		log.Error("grpc call failed", "method", method, "err", err)
		return errInternal
	default:
		return status.FromContextError(err).Err()
	}
}

// errInternal is what PHP answers for an exception that no handler caught.
var errInternal = status.Error(codes.Internal, "internal error")

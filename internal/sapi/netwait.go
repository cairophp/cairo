package sapi

import (
	"context"
	"os"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// turn is had by the one wait at a time that a socket's deadline is for: a
// socket has one deadline for all its reads, one for its writes, one for a
// listener's accepts. A fiber that waits for the turn does so under its own
// time limit and context, like the wait that follows.
type turn chan struct{}

func newTurn() turn { return make(turn, 1) }

// netDeadline is when a wait of so many seconds from now ends: never, the
// zero time, for a time that is not more than none.
func netDeadline(seconds float64) time.Time {
	if d := netTimeout(seconds); d > 0 {
		return time.Now().Add(d)
	}
	return time.Time{}
}

func netTimeout(seconds float64) time.Duration {
	if seconds <= 0 {
		return 0
	}
	return wire.Seconds(seconds)
}

// wait runs fn in turn, with deadline set on its socket, cut short when ctx
// ends. What fn did counts although ctx ended in that moment: a connection
// it accepted and the bytes it read are nowhere else.
func (t turn) wait(ctx context.Context, deadline time.Time, set func(time.Time) error, fn func() error) error {
	if err := t.take(ctx, deadline); err != nil {
		return err
	}
	defer func() { <-t }()
	_ = set(deadline)
	told := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = set(time.Unix(1, 0))
		close(told)
	})
	err := fn()
	if !stop() {
		<-told // or that deadline would come after the next line's
	}
	_ = set(time.Time{})
	return err
}

func (t turn) take(ctx context.Context, deadline time.Time) error {
	select {
	case t <- struct{}{}:
		return nil
	default:
	}
	var over <-chan time.Time
	if !deadline.IsZero() {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		over = timer.C
	}
	select {
	case t <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-over:
		return os.ErrDeadlineExceeded
	}
}

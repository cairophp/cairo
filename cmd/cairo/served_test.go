package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/wire"
)

// A program's server waits for begin(), which the process calls once it takes
// its signals: one that answered from start() on could be reached, and told
// to stop, while Go's default for SIGTERM still was to die.
func TestAProgramsServerWaitsForTheSignals(t *testing.T) {
	s := &served{decls: &declarations{}, ready: make(chan struct{})}
	s.start(&core.Engine{}, nil)
	payload, err := wire.Marshal(which{Kind: "http"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.serve(ctx, payload); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("serve() before begin(): %v", err)
	}
	s.begin()
	select {
	case <-s.ready:
	default:
		t.Error("begin() opened no server's way")
	}
}

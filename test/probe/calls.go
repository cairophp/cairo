package probe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cairophp/cairo"
)

// The other direction, for test/handlers_test.go: functions that have Go
// call the handlers of the tests' server.php, from goroutines of its own
// (probe.kick, read back with probe.kicked), from inside a function that
// waits (probe.callback) and from one that holds its PHP thread
// (probe.quickback).
func init() {
	cairo.QuickFunc("probe.kick", kick)
	cairo.QuickFunc("probe.kicked", kicked)
	cairo.Func("probe.callback", func(ctx context.Context, in calls) (any, error) {
		var out any
		return out, cairo.Call(ctx, in.Handler, in.Args, &out)
	})
	cairo.QuickFunc("probe.quickback", func(in calls) (any, error) {
		var out any
		return out, cairo.Call(context.Background(), in.Handler, in.Args, &out)
	})
	cairo.OnStart(announce)
}

// calls says which handler to call, how often at once, and how.
type calls struct {
	Handler string         `json:"handler"`
	Args    map[string]any `json:"args"`
	N       int            `json:"n"`
	Timeout int            `json:"timeout_ms"` // of each call; 0 is none
	Into    string         `json:"into"`       // "int": read the result into an int
}

// outcome is how one call ended.
type outcome struct {
	Result any    `json:"result"`
	Kind   string `json:"kind,omitempty"` // of a cairo.Error; "context" for the context's own error
	Error  string `json:"error,omitempty"`
}

// run is the calls of one kick.
type run struct {
	done     chan struct{}
	Done     bool      `json:"done"`
	Ms       int64     `json:"ms"`
	Outcomes []outcome `json:"outcomes"`
}

var (
	runs    sync.Map // id => *run
	lastRun atomic.Int64
)

// kick starts the calls and returns at once, as a function that holds its
// thread has to: the calls are Go's own, as a consumer's are, and belong to
// no request.
func kick(in calls) (int64, error) {
	r := &run{done: make(chan struct{}), Outcomes: make([]outcome, max(in.N, 1))}
	id := lastRun.Add(1)
	runs.Store(id, r)
	go func() {
		start := time.Now()
		var wg sync.WaitGroup
		for i := range r.Outcomes {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r.Outcomes[i] = call(in, i)
			}()
		}
		wg.Wait()
		r.Ms, r.Done = time.Since(start).Milliseconds(), true
		close(r.done)
	}()
	return id, nil
}

func call(in calls, i int) outcome {
	ctx := context.Background()
	if in.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(in.Timeout)*time.Millisecond)
		defer cancel()
	}
	args := map[string]any{"i": i}
	for k, v := range in.Args {
		args[k] = v
	}
	var out any
	var err error
	if in.Into == "int" {
		var n int
		err, out = cairo.Call(ctx, in.Handler, args, &n), n
	} else {
		err = cairo.Call(ctx, in.Handler, args, &out)
	}
	var failed cairo.Error
	switch {
	case err == nil:
		return outcome{Result: out}
	case errors.As(err, &failed):
		return outcome{Kind: failed.Kind, Error: failed.Message}
	}
	return outcome{Kind: "context", Error: err.Error()}
}

// kicked is the outcome of a run once all its calls have ended.
func kicked(in struct {
	ID int64 `json:"id"`
}) (*run, error) {
	v, ok := runs.Load(in.ID)
	if !ok {
		return nil, cairo.Error{Kind: "not_found", Message: "no such run"}
	}
	r := v.(*run)
	select {
	case <-r.done:
		runs.Delete(in.ID)
		return r, nil
	default:
		return &run{}, nil
	}
}

// announce is what the tests' binary starts with every server: it does
// nothing unless CAIRO_PROBE_START names a handler, which it then calls
// once and, when the server stops, says so.
func announce(ctx context.Context) error {
	handler := os.Getenv("CAIRO_PROBE_START")
	if handler == "" {
		return nil
	}
	var out any
	if err := cairo.Call(ctx, handler, map[string]any{"from": "OnStart"}, &out); err != nil {
		return err
	}
	<-ctx.Done()
	// What a consumer that is slow to stop gets: no call, and no wait.
	err := cairo.Call(context.Background(), handler, nil, nil)
	fmt.Fprintln(os.Stderr, "probe: the server stopped, OnStart's context ended, and a call then:", err)
	return nil
}

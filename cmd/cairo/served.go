package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/grpcserver"
	"github.com/cairophp/cairo/internal/httpserver"
	"github.com/cairophp/cairo/internal/telemetry"
	"github.com/cairophp/cairo/internal/wire"
)

// served is the servers of the process that listen: those that a Cairo\App
// declares all at once, and each of a program's from its serve() on.
type served struct {
	decls  *declarations
	grace  time.Duration // for the last requests of a server that the program shuts down
	log    *slog.Logger
	engine *core.Engine
	tel    *telemetry.Telemetry
	ready  chan struct{} // closed once the process takes its signals: the servers may answer
	ended  chan struct{} // closed when the program has ended and its thread has requests to answer
	down   chan struct{} // closed when every server has stopped

	mu       sync.Mutex
	servers  map[which]*listening
	shut     map[which]bool // shut down before they were served
	stopping bool
}

// which names a server of the declaration.
type which struct {
	Kind  string `json:"kind"`
	Index int    `json:"index"`
}

type listening struct {
	server
	stop    sync.Once
	stopped chan struct{} // closed when its last requests are answered
}

// Shutdown stops the server once: the process that ends may find the program
// at it, and waits for that.
func (l *listening) Shutdown(ctx context.Context) (err error) {
	l.stop.Do(func() {
		defer close(l.stopped)
		err = l.server.Shutdown(ctx)
	})
	return err
}

func newServed(decls *declarations, grace time.Duration, log *slog.Logger) *served {
	s := &served{
		decls: decls, grace: grace, log: log, ready: make(chan struct{}), ended: make(chan struct{}), down: make(chan struct{}),
		servers: map[which]*listening{}, shut: map[which]bool{},
	}
	core.RegisterOp("server.serve", s.serve)
	core.RegisterOp("server.shutdown", s.shutdown)
	core.RegisterOp("server.stop", s.stop)
	return s
}

func (s *served) start(e *core.Engine, tel *telemetry.Telemetry) {
	s.engine, s.tel = e, tel
}

// all has every declared server listen.
func (s *served) all() error {
	for i := range s.decls.http {
		if _, err := s.listen(which{"http", i}); err != nil {
			return err
		}
	}
	for i := range s.decls.grpc {
		if _, err := s.listen(which{"grpc", i}); err != nil {
			return err
		}
	}
	return nil
}

// begin has the servers that listen answer, and their errors come on the
// channel it returns. A program serves its own, from now on, and its serve()
// tells of them.
func (s *served) begin() <-chan error {
	close(s.ready)
	if s.engine.HasMain() {
		return nil
	}
	errs := make(chan error, len(s.servers))
	for _, l := range s.servers {
		go func() { errs <- l.Serve() }()
	}
	return errs
}

// listen has the server listen; nil when the process ends, or the program has
// shut it down already.
func (s *served) listen(w which) (*listening, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || s.shut[w] {
		return nil, nil
	}
	if s.servers[w] != nil {
		return nil, errors.New("this server is served already")
	}
	var srv server
	var err error
	var address string
	var has []any
	if w.Kind == "http" {
		d := s.decls.http[w.Index]
		address, has = d.Listen, []any{"routes", len(d.Routes), "tls", d.TLS != nil}
		srv, err = httpserver.New(d, s.engine, s.log, s.tel)
	} else {
		d := s.decls.grpc[w.Index]
		address, has = d.Listen, []any{"services", len(d.Services), "tls", d.TLS != nil}
		srv, err = grpcserver.New(d, s.engine, s.log, s.tel)
	}
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", w.Kind, address, err)
	}
	l := &listening{server: srv, stopped: make(chan struct{})}
	s.servers[w] = l
	s.log.Info(w.Kind+" server listening", append([]any{"addr", srv.Addr()}, has...)...)
	return l, nil
}

// serve is the operation behind serve() of Cairo\Http\Server and
// Cairo\Grpc\Server: it ends when the server has.
func (s *served) serve(ctx context.Context, payload []byte) (any, error) {
	var w which
	if err := wire.Unmarshal(payload, &w); err != nil {
		return nil, err
	}
	select {
	case <-s.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	l, err := s.listen(w)
	if l == nil {
		return nil, err
	}
	failed := make(chan error, 1)
	go func() {
		if err := l.Serve(); err != nil {
			failed <- err
		}
	}()
	select {
	case <-l.stopped:
		return nil, nil
	case err := <-failed:
		return nil, err
	case <-ctx.Done(): // the program ends, and its servers with it
		return nil, ctx.Err()
	}
}

// shutdown is the operation behind shutdown() of a program's server. The
// caller's context ends its wait alone: the server is on its way out.
func (s *served) shutdown(ctx context.Context, payload []byte) (any, error) {
	var w which
	if err := wire.Unmarshal(payload, &w); err != nil {
		return nil, err
	}
	s.mu.Lock()
	l := s.servers[w]
	s.shut[w] = true
	s.mu.Unlock()
	if l == nil {
		return nil, nil
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), s.grace)
		defer cancel()
		_ = l.Shutdown(ctx)
	}()
	select {
	case <-l.stopped:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// stop is the operation of a program that has ended on the one thread that
// also answers its requests: the process stops the servers, and the thread
// ends once the last request is answered. A thread ends once.
func (s *served) stop(ctx context.Context, _ []byte) (any, error) {
	close(s.ended)
	select {
	case <-s.down:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// close returns the servers that listen, for the process to stop them; no
// other begins from now on.
func (s *served) close() []server {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopping = true
	var all []server
	for _, l := range s.servers {
		all = append(all, l)
	}
	return all
}

// removeUploads deletes what the HTTP servers kept of uploads for PHP, which
// has ended.
func (s *served) removeUploads() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.servers {
		if h, ok := l.server.(*httpserver.Server); ok {
			h.RemoveUploads()
		}
	}
}

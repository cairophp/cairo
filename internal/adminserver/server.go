// Package adminserver serves the admin API (package admin) on a Unix socket
// of the running server.
package adminserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/cairophp/cairo/admin"
)

// Runtime is what the API reports and acts on.
type Runtime interface {
	Info() admin.Info
	Stats() admin.Stats
	Config() admin.Config
	Reload() error
	Drain()
	Stop()
}

// Server is the API on its socket.
type Server struct {
	path string
	http *http.Server
	ln   net.Listener
}

// Listen makes the socket at path and serves the API on it, until Close.
func Listen(path string, rt Runtime, logs *Logs, log *slog.Logger) (*Server, error) {
	ln, err := listen(path)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, _ *http.Request) { reply(w, rt.Info()) })
	mux.HandleFunc("GET /v1/stats", func(w http.ResponseWriter, _ *http.Request) { reply(w, rt.Stats()) })
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, _ *http.Request) { reply(w, rt.Config()) })
	mux.HandleFunc("POST /v1/reload", func(w http.ResponseWriter, _ *http.Request) { act(w, rt.Reload()) })
	mux.HandleFunc("POST /v1/drain", func(w http.ResponseWriter, _ *http.Request) { rt.Drain(); act(w, nil) })
	mux.HandleFunc("POST /v1/stop", func(w http.ResponseWriter, _ *http.Request) { act(w, nil); go rt.Stop() })
	mux.HandleFunc("GET /v1/logs", logs.serve)
	s := &Server{path: path, ln: ln, http: &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}}
	go func() {
		if err := s.http.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Warn("admin socket", "err", err)
		}
	}()
	return s, nil
}

// Close stops serving and removes the socket.
func (s *Server) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.http.Shutdown(ctx)
	_ = os.Remove(s.path)
}

// listen makes the socket in a directory that is the user's alone, which is
// what keeps everyone else out: the directory is made so, and one that is
// not (another user made it first, in /tmp) is refused. A socket there that
// answers is another server's; one that does not is left from a server that
// died, and replaced. Any other file at the path is refused.
func listen(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := admin.CheckDir(dir); err != nil {
		return nil, err
	}
	if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
		c.Close()
		return nil, fmt.Errorf("%s: another server answers there", path)
	}
	// Only a socket is replaced: a path that names another file is a mistake.
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSocket == 0 {
		return nil, fmt.Errorf("%s: not a socket, left alone", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var ln net.Listener
	err := admin.Private(func() (err error) {
		ln, err = net.Listen("unix", path) // 0600 as it is made
		return err
	})
	return ln, err
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func act(w http.ResponseWriter, err error) {
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		reply(w, admin.Answer{Error: err.Error()})
		return
	}
	reply(w, admin.Answer{Done: true})
}

// serve writes the kept lines, and with ?follow=1 each new one as it comes,
// until the client leaves or falls behind.
func (l *Logs) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if r.URL.Query().Get("follow") == "" {
		for _, line := range l.recent() {
			_, _ = w.Write(line)
		}
		return
	}
	recent, lines, stop, ok := l.follow()
	if !ok {
		http.Error(w, "too many clients follow the logs", http.StatusServiceUnavailable)
		return
	}
	defer stop()
	// Each write has followStall: a client that stops reading is let go,
	// where its write would wait for ever.
	rc := http.NewResponseController(w)
	write := func(line []byte) error {
		_ = rc.SetWriteDeadline(time.Now().Add(followStall))
		_, err := w.Write(line)
		return err
	}
	for _, line := range recent {
		if write(line) != nil {
			return
		}
	}
	for {
		_ = rc.SetWriteDeadline(time.Now().Add(followStall))
		if rc.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case line, open := <-lines:
			if !open || write(line) != nil {
				return
			}
		}
	}
}

// followStall is how long a write to a client that follows the logs may wait.
var followStall = 30 * time.Second

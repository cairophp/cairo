package adminserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cairophp/cairo/admin"
)

type fake struct {
	reloadErr error
	drained   int
	stopped   chan struct{}
}

func (f *fake) Info() admin.Info     { return admin.Info{Version: "v9", PID: 7} }
func (f *fake) Stats() admin.Stats   { return admin.Stats{Threads: 3} }
func (f *fake) Config() admin.Config { return admin.Config{File: "/app/cairo.yml"} }
func (f *fake) Reload() error        { return f.reloadErr }
func (f *fake) Drain()               { f.drained++ }
func (f *fake) Stop()                { close(f.stopped) }

func serve(t *testing.T, rt Runtime, logs *Logs) *admin.Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "run", "a.sock")
	s, err := Listen(path, rt, logs, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("socket %v, %v: want 0600", fi.Mode(), err)
	}
	return admin.Dial(path)
}

func TestAPI(t *testing.T) {
	rt := &fake{stopped: make(chan struct{})}
	logs := NewLogs()
	fmt.Fprint(logs, "one\n")
	c := serve(t, rt, logs)
	ctx := context.Background()
	if info, err := c.Info(ctx); err != nil || info.Version != "v9" || info.PID != 7 {
		t.Errorf("info %+v, %v", info, err)
	}
	if s, err := c.Stats(ctx); err != nil || s.Threads != 3 {
		t.Errorf("stats %+v, %v", s, err)
	}
	if cfg, err := c.Config(ctx); err != nil || cfg.File != "/app/cairo.yml" {
		t.Errorf("config %+v, %v", cfg, err)
	}
	if err := c.Reload(ctx); err != nil {
		t.Error(err)
	}
	rt.reloadErr = errors.New("declares other servers")
	if err := c.Reload(ctx); err == nil || err.Error() != "declares other servers" {
		t.Errorf("a reload that failed: %v", err)
	}
	if err := c.Drain(ctx); err != nil || rt.drained != 1 {
		t.Errorf("drain: %v, %d", err, rt.drained)
	}
	var out bytes.Buffer
	if err := c.Logs(ctx, false, &out); err != nil || out.String() != "one\n" {
		t.Errorf("logs %q, %v", out.String(), err)
	}
	if err := c.Stop(ctx); err != nil {
		t.Error(err)
	}
	select {
	case <-rt.stopped:
	case <-time.After(5 * time.Second):
		t.Error("not stopped")
	}
}

func TestLogsFollow(t *testing.T) {
	logs := NewLogs()
	c := serve(t, &fake{}, logs)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, w := ioPipe()
	go func() { _ = c.Logs(ctx, true, w) }()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(r.String(), "two") && time.Now().Before(deadline) {
		fmt.Fprint(logs, "two\n")
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(r.String(), "two") {
		t.Errorf("followed %q", r.String())
	}
}

// ioPipe is a writer whose contents can be read while it is written.
func ioPipe() (*syncBuffer, *syncBuffer) { b := &syncBuffer{}; return b, b }

type syncBuffer struct {
	mu  chan struct{}
	buf bytes.Buffer
}

func (b *syncBuffer) lock() {
	if b.mu == nil {
		b.mu = make(chan struct{}, 1)
	}
	b.mu <- struct{}{}
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.lock()
	defer func() { <-b.mu }()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.lock()
	defer func() { <-b.mu }()
	return b.buf.String()
}

func TestLogsKeepTheLast(t *testing.T) {
	logs := NewLogs()
	for i := 0; i < keptLines+5; i++ {
		fmt.Fprintf(logs, "%d\n", i)
	}
	got := logs.recent()
	if len(got) != keptLines || string(got[0]) != "5\n" || string(got[keptLines-1]) != fmt.Sprintf("%d\n", keptLines+4) {
		t.Errorf("kept %d lines, from %q to %q", len(got), got[0], got[len(got)-1])
	}
	_, lines, _, ok := logs.follow()
	if !ok {
		t.Fatal("no follower")
	}
	for i := 0; i < followQueue+1; i++ {
		fmt.Fprint(logs, "x\n")
	}
	n := 0
	for range lines {
		n++
	}
	if n != followQueue {
		t.Errorf("a follower that fell behind got %d lines before it was dropped, want %d", n, followQueue)
	}
}

// A directory that others may use is refused: a socket there could be
// anybody's.
func TestListenRefusesASharedDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(filepath.Join(dir, "a.sock"), &fake{}, NewLogs(), slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), "0700") {
		t.Errorf("got %v", err)
	}
}

// A socket that answers is another server's; one that does not is left
// from a server that died, and replaced.
func TestListenTakesAStaleSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run", "a.sock")
	first, err := Listen(path, &fake{}, NewLogs(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(path, &fake{}, NewLogs(), slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), "another server") {
		t.Errorf("a socket that answers: %v", err)
	}
	// As a server that died: the socket is closed and its file stays.
	first.ln.(*net.UnixListener).SetUnlinkOnClose(false)
	first.ln.Close()
	second, err := Listen(path, &fake{}, NewLogs(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("a stale socket: %v", err)
	}
	second.Close()
}

// A path that names a file that is no socket (a mistake in admin.socket) is
// refused, and the file is left as it was.
func TestListenLeavesAFileThatIsNoSocket(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "keys")
	if err := os.WriteFile(path, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(path, &fake{}, NewLogs(), slog.New(slog.DiscardHandler)); err == nil {
		t.Error("Listen took the path of a file that is no socket")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "kept" {
		t.Errorf("the file is now %q, %v; want it left as it was", b, err)
	}
}

// A client that follows the logs and stops reading is let go once a write
// has waited followStall: its connection ends.
func TestLogsFollowerThatStopsReadingIsLetGo(t *testing.T) {
	was := followStall
	followStall = 200 * time.Millisecond
	t.Cleanup(func() { followStall = was })
	logs := NewLogs()
	path := filepath.Join(t.TempDir(), "run", "a.sock")
	s, err := Listen(path, &fake{}, logs, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := fmt.Fprint(conn, "GET /v1/logs?follow=1 HTTP/1.1\r\nHost: cairo\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	// Lines until the socket's buffers are full and a write waits, then a
	// while past the stall: by then the server has let the client go.
	line := strings.Repeat("x", 4095) + "\n"
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		fmt.Fprint(logs, line)
		time.Sleep(time.Millisecond)
	}
	time.Sleep(4 * followStall)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.Copy(io.Discard, conn); err != nil {
		t.Errorf("the connection of a client that stopped reading is still open: %v", err)
	}
}

// A server that starts at the path while the one before it still has a client
// to wait for keeps its socket.
func TestCloseLeavesTheNextServersSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run", "a.sock")
	logs := NewLogs()
	old, err := Listen(path, &fake{}, logs, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, w := ioPipe()
	go func() { _ = admin.Dial(path).Logs(ctx, true, w) }()
	fmt.Fprint(logs, "one\n")
	eventually(t, "the logs are followed", func() bool { return strings.Contains(r.String(), "one") })

	closed := make(chan struct{})
	go func() { old.Close(); close(closed) }()
	eventually(t, "the first server's socket is gone", func() bool { _, err := os.Lstat(path); return err != nil })
	next, err := Listen(path, &fake{}, NewLogs(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	select {
	case <-closed:
		t.Fatal("the first server had closed by then, so this shows nothing")
	default:
	}
	<-closed
	if info, err := admin.Dial(path).Info(context.Background()); err != nil || info.PID != 7 {
		t.Errorf("the second server at its socket: %+v, %v", info, err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not after 5 s: %s", what)
		}
	}
}

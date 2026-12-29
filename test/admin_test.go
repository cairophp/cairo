package test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The admin API of a server that has a cairo.yml: cairo admin in the app's
// directory finds its socket, reports the server, reloads its code, and
// stops it as SIGTERM would. (A program's reload: TestRunStartsAnewForNewCode.)
func TestAdminAPI(t *testing.T) {
	addr := freeAddr()
	env := append(os.Environ(), "CAIRO_HTTP="+addr, "XDG_RUNTIME_DIR="+t.TempDir())
	s := serveWithAdmin(t, appWithFile(t, "testdata/reload/server.php", "threads: 2\n"), addr, env)
	var info struct {
		PID     int
		Mode    string
		Servers []struct{ Kind, Listen string }
	}
	if err := json.Unmarshal([]byte(s.admin("info")), &info); err != nil {
		t.Fatal(err)
	}
	if info.PID != s.cmd.Process.Pid || info.Mode != "fibers" || len(info.Servers) != 1 || info.Servers[0].Listen != addr {
		t.Errorf("info %+v", info)
	}
	var stats struct{ Threads, Reloads int }
	s.admin("reload")
	if err := json.Unmarshal([]byte(s.admin("stats")), &stats); err != nil || stats.Threads != 2 || stats.Reloads != 1 {
		t.Errorf("stats %+v, %v", stats, err)
	}
	if logs := s.admin("logs"); !strings.Contains(logs, "php code reloaded") {
		t.Errorf("logs lack the reload:\n%s", logs)
	}
	s.stop()
}

// A socket that cairo.yml names is where the server listens, in a directory
// it makes for its user alone, and where cairo admin looks with no --socket.
func TestAdminSocketOfTheFile(t *testing.T) {
	addr := freeAddr()
	dir := appWithFile(t, "../examples/config/server.php", "threads: 1\nhttp:\n  - listen: "+addr+"\nadmin:\n  socket: run/admin.sock\n")
	s := serveWithAdmin(t, dir, addr, os.Environ())
	if _, err := os.Stat(filepath.Join(dir, "run", "admin.sock")); err != nil {
		t.Fatalf("no socket where cairo.yml names it: %v", err)
	}
	var stats struct{ Threads int }
	if err := json.Unmarshal([]byte(s.admin("stats")), &stats); err != nil || stats.Threads != 1 {
		t.Errorf("stats %+v, %v", stats, err)
	}
	s.stop()
}

// appWithFile is a directory with a cairo.yml of the settings given, whose
// entry is a file of another directory.
func appWithFile(t *testing.T, entry, settings string) string {
	t.Helper()
	entry, err := filepath.Abs(entry)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cairo.yml"), []byte("app:\n  entry: "+entry+"\n"+settings), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

type adminServer struct {
	t      *testing.T
	cmd    *exec.Cmd
	dir    string
	env    []string
	exited chan struct{}
	err    error
}

// serveWithAdmin runs cairo run in dir until the test ends.
func serveWithAdmin(t *testing.T, dir, addr string, env []string) *adminServer {
	t.Helper()
	s := &adminServer{t: t, cmd: exec.Command(cairoBin, "run"), dir: dir, env: env, exited: make(chan struct{})}
	s.cmd.Dir, s.cmd.Env = dir, env
	s.cmd.Stdout, s.cmd.Stderr = os.Stderr, os.Stderr
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { s.err = s.cmd.Wait(); close(s.exited) }()
	t.Cleanup(func() {
		_ = s.cmd.Process.Kill()
		<-s.exited
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	// The admin socket is made after the HTTP server listens.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		cmd := exec.Command(cairoBin, "admin", "info")
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the admin socket did not answer: %v\n%s", err, out)
		}
	}
	return s
}

// admin runs cairo admin in the server's directory.
func (s *adminServer) admin(args ...string) string {
	s.t.Helper()
	cmd := exec.Command(cairoBin, append([]string{"admin"}, args...)...)
	cmd.Dir, cmd.Env = s.dir, s.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatalf("cairo admin %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// stop stops the server through the API and waits for it to end well.
func (s *adminServer) stop() {
	s.t.Helper()
	s.admin("stop")
	select {
	case <-s.exited:
		if s.err != nil {
			s.t.Errorf("the server ended with %v", s.err)
		}
	case <-time.After(15 * time.Second):
		s.t.Error("the server did not stop")
	}
}

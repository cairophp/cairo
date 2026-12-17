package test

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The admin API of a server that has a cairo.yml: cairo admin in the app's
// directory finds its socket, reports the server, reloads its code, and
// stops it as SIGTERM would.
func TestAdminAPI(t *testing.T) {
	addr := freeAddr()
	env := append(os.Environ(), "CAIRO_HTTP="+addr, "XDG_RUNTIME_DIR="+t.TempDir())
	server := exec.Command(cairoBin, "serve")
	server.Dir, server.Env = "../examples/config", env
	server.Stdout, server.Stderr = os.Stderr, os.Stderr
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	var waitErr error
	go func() { waitErr = server.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = server.Process.Kill()
		<-exited
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	adm := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(cairoBin, append([]string{"admin"}, args...)...)
		cmd.Dir, cmd.Env = "../examples/config", env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("cairo admin %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	var info struct {
		PID     int
		Mode    string
		Servers []struct{ Kind, Listen string }
	}
	if err := json.Unmarshal([]byte(adm("info")), &info); err != nil {
		t.Fatal(err)
	}
	if info.PID != server.Process.Pid || info.Mode != "fibers" || len(info.Servers) != 1 || info.Servers[0].Listen != addr {
		t.Errorf("info %+v", info)
	}
	var stats struct{ Threads, Reloads int }
	adm("reload")
	if err := json.Unmarshal([]byte(adm("stats")), &stats); err != nil || stats.Threads != 2 || stats.Reloads != 1 {
		t.Errorf("stats %+v, %v", stats, err)
	}
	if logs := adm("logs"); !strings.Contains(logs, "php code reloaded") {
		t.Errorf("logs lack the reload:\n%s", logs)
	}
	adm("stop")
	select {
	case <-exited:
		if waitErr != nil {
			t.Errorf("the server ended with %v", waitErr)
		}
	case <-time.After(15 * time.Second):
		t.Error("the server did not stop")
	}
}

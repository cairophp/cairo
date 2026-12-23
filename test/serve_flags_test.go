package test

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// plainApp makes a folder with one script, for `cairo serve DIR`.
func plainApp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.php"), []byte("<?php echo 'plain';\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// serveArgs runs bin with the arguments as they are given, logs to log, and
// waits until it listens on addr. It returns the process id.
func serveArgs(t *testing.T, bin string, env []string, log io.Writer, addr string, args ...string) int {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatalf("%q: %v", args, err)
	}
	return cmd.Process.Pid
}

// The flags of cairo serve count on either side of the server file: a flag
// after the file is not dropped because another stands before it.
func TestServeReadsFlagsOnBothSidesOfTheFile(t *testing.T) {
	dir := plainApp(t)
	for _, order := range []func(addr string) []string{
		func(addr string) []string { return []string{"serve", "--threads", "1", dir, "--listen", addr} },
		func(addr string) []string { return []string{"serve", dir, "--threads", "1", "--listen", addr} },
		func(addr string) []string { return []string{"serve", "--listen", addr, "--threads", "1", dir} },
		func(addr string) []string { return []string{"serve", "--listen", addr, "--threads", "1", "--", dir} },
	} {
		addr := freeAddr()
		args := order(addr)
		serveArgs(t, cairoBin, nil, os.Stderr, addr, args...)
		resp, err := http.Get("http://" + addr + "/")
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != "plain" {
			t.Errorf("%q: answered %q", args, body)
		}
	}
}

// Two server files are a mistake that the command names, not one file
// served and the other forgotten.
func TestServeTakesOneFile(t *testing.T) {
	dir := plainApp(t)
	out, err := exec.Command(cairoBin, "serve", dir, "--threads", "1", "other.php").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "takes one argument") || !strings.Contains(string(out), "other.php") {
		t.Fatalf("cairo serve with two files: %v\n%s", err, out)
	}
}

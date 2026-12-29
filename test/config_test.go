package test

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// startIn starts cairo serve in dir with args, and stops it when the test
// ends.
func startIn(t *testing.T, dir, addr string, env []string, args ...string) {
	t.Helper()
	if len(args) == 0 {
		args = []string{"run"}
	} else {
		args = append([]string{"serve"}, args...)
	}
	cmd := exec.Command(cairoBin, args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+addr), env...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
}

// cairo run with no file runs the app of cairo.yml in the current
// directory: its entry, its php.ini and ini settings, its threads and its
// HTTP server, to which server.php adds the routes.
func TestConfigFileServesTheApp(t *testing.T) {
	addr := freeAddr()
	startIn(t, "../examples/config", addr, nil)
	_, got := body(t, "http://"+addr+"/settings")
	var settings map[string]any
	if err := json.Unmarshal(got, &settings); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	want := map[string]any{"memory_limit": "96M", "precision": "10", "timezone": "Africa/Cairo", "php_ini": "php.ini", "threads_set_in_file": true, "http_in_file": true, "grpc_in_file": false}
	for k, v := range want {
		if settings[k] != v {
			t.Errorf("%s: got %v, want %v", k, settings[k], v)
		}
	}
	if _, got := body(t, "http://"+addr+"/hello.txt"); !strings.HasPrefix(string(got), "served by Go") {
		t.Errorf("public_dir: got %q", got)
	}
	if status, _ := body(t, "http://"+addr+"/healthz"); status != http.StatusOK {
		t.Errorf("health: %d", status)
	}
}

// A cairo.yml without php_ini starts PHP with Cairo's defaults alone: no
// php.ini that $PHPRC or PHP's search would find.
func TestConfigFileWithoutPHPIni(t *testing.T) {
	addr := freeAddr()
	dir, _ := filepath.Abs("testdata/config")
	startIn(t, dir, addr, []string{"PHPRC=" + filepath.Join(dir, "rc.ini")}, "--config", "noini.yml")
	if _, got := body(t, "http://"+addr+"/"); string(got) != "128M false" {
		t.Errorf("got %q, want PHP's default memory_limit and no php.ini", got)
	}
}

// A setting in cairo.yml and in the code is an error that names both.
func TestConfigFileAndCodeSetTheSameSetting(t *testing.T) {
	cmd := exec.Command(cairoBin, "serve", "conflict.php", "--config", "conflict.yml")
	cmd.Dir = "testdata/config"
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+freeAddr())
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("the server started")
	}
	for _, want := range []string{"threads() is set in ", "conflict.yml:1 (threads) and in ", "conflict.php:8"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the error lacks %q:\n%s", want, out)
		}
	}
}

// A mistake in cairo.yml stops the server before PHP starts, at its line.
func TestConfigFileMistake(t *testing.T) {
	cmd := exec.Command(cairoBin, "serve", "--config", "typo.yml")
	cmd.Dir = "testdata/config"
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "typo.yml:3: limits.max_request: no such setting") {
		t.Errorf("%v: %s", err, out)
	}
}

// cairo php in the project's directory has the server's php.ini and ini
// settings; -d comes after them, and -n leaves them out.
func TestConfigFileForPHPCommandLine(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"-r", `echo ini_get("memory_limit"), " ", date_default_timezone_get();`}, "96M Africa/Cairo"},
		{[]string{"-d", "memory_limit=1G", "-r", `echo ini_get("memory_limit");`}, "1G"},
		{[]string{"-n", "-r", `echo ini_get("memory_limit");`}, "128M"},
	} {
		cmd := exec.Command(cairoBin, append([]string{"php"}, c.args...)...)
		cmd.Dir = "../examples/config"
		out, err := cmd.CombinedOutput()
		if err != nil || string(out) != c.want {
			t.Errorf("cairo php %v: got %q, %v; want %q", c.args, out, err, c.want)
		}
	}
}

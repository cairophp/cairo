package test

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// waitsExtension builds testdata/waits-ext/waits.c for the PHP of the binary
// under test and returns the environment that loads it. The test is skipped
// where that cannot be: no C compiler or php-config, or a binary that loads
// no extension (the static one).
func waitsExtension(t *testing.T) []string {
	t.Helper()
	return testExtension(t, "waits")
}

// testExtension does that for the extension name, of testdata/<name>-ext/<name>.c.
func testExtension(t *testing.T, name string) []string {
	t.Helper()
	cc, includes := phpIncludes(t)
	dir := t.TempDir()
	args := append([]string{"-shared", "-fPIC", "-O2", "-o", filepath.Join(dir, name+".so"), "testdata/" + name + "-ext/" + name + ".c"},
		includes...)
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	ini := "extension=" + filepath.Join(dir, name+".so") + "\n"
	if err := os.WriteFile(filepath.Join(dir, name+".ini"), []byte(ini), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"PHP_INI_SCAN_DIR=" + dir}
	loaded := exec.Command(cairoBin, "php", "-r", `exit(extension_loaded("`+name+`") ? 0 : 1);`)
	loaded.Env = append(os.Environ(), env...)
	if err := loaded.Run(); err != nil {
		t.Skip("the binary under test does not load the test extension")
	}
	return env
}

// phpConfig is the php-config of the PHP under test (beside PHP_BIN, or of
// /opt/php-zts), or "" where there is none.
func phpConfig() string {
	for _, dir := range []string{filepath.Dir(os.Getenv("PHP_BIN")), "/opt/php-zts/bin"} {
		if _, err := os.Stat(filepath.Join(dir, "php-config")); err == nil {
			return filepath.Join(dir, "php-config")
		}
	}
	return ""
}

// phpIncludes returns the C compiler and the flags that name the headers of
// the PHP under test, and skips the test where there is none.
func phpIncludes(t *testing.T) (cc string, includes []string) {
	t.Helper()
	config := phpConfig()
	cc, err := exec.LookPath("cc")
	if config == "" || err != nil {
		t.Skip("no php-config (beside PHP_BIN) or no C compiler to build the test extension")
	}
	out, err := exec.Command(config, "--includes").Output()
	if err != nil {
		t.Fatal(err)
	}
	return cc, strings.Fields(string(out))
}

// A record lock (fcntl()'s, lockf()'s) that another process holds suspends
// only the fiber that waits for it, the context's deadline ends the wait,
// and the call goes on once the lock is free.
func TestRecordLockSuspendsOnlyTheFiber(t *testing.T) {
	s := serveOnOneThread(t, "testdata/waits-ext/server.php", waitsExtension(t)...)
	whole := func(kind int16) *syscall.Flock_t { return &syscall.Flock_t{Type: kind} }

	for _, call := range []string{"fcntl", "lockf"} {
		file := filepath.Join(t.TempDir(), "locked")
		held, err := os.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		if err := syscall.FcntlFlock(held.Fd(), syscall.F_SETLK, whole(syscall.F_WRLCK)); err != nil {
			t.Fatal(err)
		}
		path := "/lock?file=" + url.QueryEscape(file)
		if call == "lockf" {
			path += "&lockf=1"
		}

		var lock map[string]any
		decode(t, s.whileWaiting(t, path+"&within=0.2"), &lock)
		if waited, _ := lock["waited"].(float64); lock["errno"] != "deadline" || waited < 0.15 || waited > 0.5 {
			t.Errorf("%s under a deadline of 0.2s, on a file that stays locked: %v", call, lock)
		}

		time.AfterFunc(500*time.Millisecond, func() { _ = syscall.FcntlFlock(held.Fd(), syscall.F_SETLK, whole(syscall.F_UNLCK)) })
		decode(t, s.whileWaiting(t, path), &lock)
		if waited, _ := lock["waited"].(float64); lock["errno"] != float64(0) || waited < 0.3 || waited > 1 {
			t.Errorf("%s on a file locked for 0.5s: %v", call, lock)
		}
	}
}

// A library that waits in an epoll of its own suspends only the fiber, and
// its wait ends with the epoll's first event.
func TestLibraryEpollSuspendsOnlyTheFiber(t *testing.T) {
	s := serveOnOneThread(t, "testdata/waits-ext/server.php", waitsExtension(t)...)
	var got struct {
		Events int
		Waited float64
	}
	decode(t, s.whileWaiting(t, "/epoll?ms=500"), &got)
	if got.Events != 1 || got.Waited < 0.3 || got.Waited > 1 {
		t.Errorf("an epoll with one event after 0.5s: %+v", got)
	}
}

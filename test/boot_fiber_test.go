package test

import (
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A Fiber that server.php starts while it runs, before any request, calls
// into Cairo's Go code from its own stack as a request's fiber does: a
// fatal error in it ends the start with PHP's fatal error, and a native
// function answers it.
func TestAFiberOfServerPHPRunsAsARequestsDoes(t *testing.T) {
	ends := func(t *testing.T, file, want string) {
		t.Helper()
		logs := &syncBuffer{}
		cmd := exec.Command(cairoBin, "serve", "testdata/boot-fiber/"+file, "--threads", "1", "--offload-threads", "1")
		cmd.Env = append(os.Environ(), "CAIRO_HTTP="+freeAddr())
		cmd.Stdout, cmd.Stderr = logs, logs
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		select {
		case err := <-exited:
			if err == nil {
				t.Errorf("%s: the server ended cleanly", file)
			}
		case <-time.After(20 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
			t.Errorf("%s: the server went on after the fatal error", file)
		}
		for _, w := range []string{want, "server.php failed during the declare phase"} {
			if !strings.Contains(logs.String(), w) {
				t.Errorf("%s: the log does not say %q:\n%s", file, w, logs.String())
			}
		}
		if strings.Contains(logs.String(), "goroutine ") {
			t.Errorf("%s: the process ended in Go's runtime:\n%s", file, logs.String())
		}
	}

	t.Run("a fatal error", func(t *testing.T) {
		needsMemoryLimit(t)
		ends(t, "fatal.php", "PHP Fatal error:  Allowed memory size")
	})

	t.Run("a fatal error at the switch as it ends", func(t *testing.T) {
		needsNative(t)
		ends(t, "switch-fault.php", "a fatal error at a fiber switch, made by a test")
	})

	t.Run("a native function", func(t *testing.T) {
		needsNative(t)
		addr := freeAddr()
		logs := &syncBuffer{}
		cmd := exec.Command(cairoBin, "serve", "testdata/boot-fiber/native.php", "--threads", "1", "--offload-threads", "1")
		cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr)
		cmd.Stdout, cmd.Stderr = logs, logs
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		t.Cleanup(func() {
			_ = cmd.Process.Signal(os.Interrupt)
			<-exited
			if t.Failed() {
				t.Logf("server log:\n%s", logs.String())
			}
		})
		if err := waitFor(addr, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		resp, err := http.Get("http://" + addr + "/ok")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		waitUntil(t, "the fiber's line", func() bool {
			return strings.Contains(logs.String(), `from a fiber of server.php: {\"said\":\"hello\"}`) ||
				strings.Contains(logs.String(), `from a fiber of server.php: {"said":"hello"}`)
		})
	})
}

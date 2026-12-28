package test

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A static whose declared value cannot be worked out (it names a class of a
// package that is not installed) is an error at the first use of its class,
// which the app never makes. The detector, which reads every static, leaves
// that one out: the thread lives on and the other statics are still watched.
func TestDetectLeaksPassesAStaticItCannotRead(t *testing.T) {
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "testdata/leaks/server.php")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr)
	var logs syncBuffer
	cmd.Stdout, cmd.Stderr = os.Stderr, &logs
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
	ask := func(path string) string {
		t.Helper()
		resp, err := http.Get("http://" + addr + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: status %d, %v\n%s", path, resp.StatusCode, err, logs.String())
		}
		return string(body)
	}
	thread := ask("/thread")
	ask("/load")
	for _, name := range []string{"a", "b", "c", "d"} {
		ask("/see?name=" + name)
	}
	if now := ask("/thread"); now != thread {
		t.Errorf("the PHP thread ended after the class was loaded:\n%s", logs.String())
	}
	const want = "static=Seen::$last"
	for deadline := time.Now().Add(2 * time.Second); !strings.Contains(logs.String(), want) && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
	}
	if all := logs.String(); !strings.Contains(all, want) || strings.Contains(all, "NotInstalled") {
		t.Errorf("want %s in the log and nothing about the class that is not there:\n%s", want, all)
	}
}

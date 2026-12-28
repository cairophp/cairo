package test

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A request that passes PHP's hard memory limit ends alone. PHP means to end
// its process there: it takes the lock of its temporary files for good and
// removes the files of every thread. The next request to make one waited for
// that lock for ever, and so did the next one past the limit.
func TestHardMemoryLimitLeavesTemporaryFilesAlone(t *testing.T) {
	needsMemoryLimit(t)
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			get := startHardLimit(t, mode)
			dir := t.TempDir()
			started, until := filepath.Join(dir, "started"), filepath.Join(dir, "until")
			kept := make(chan string, 1)
			go func() {
				_, body := get("/keeps?" + url.Values{"started": {started}, "until": {until}}.Encode())
				kept <- body
			}()
			waitUntil(t, "a request has a temporary file", func() bool {
				_, err := os.Stat(started)
				return err == nil
			})
			for i := 0; i < 2; i++ {
				if code, body := get("/hard"); code != 500 {
					t.Fatalf("/hard #%d: %d %q, want 500", i+1, code, body)
				}
				if code, body := get("/temporary"); code != 200 || body != "kept" {
					t.Fatalf("a temporary file after /hard #%d: %d %q, want 200 kept", i+1, code, body)
				}
			}
			if err := os.WriteFile(until, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if body := <-kept; body != "there" { // /hard went to the other thread
				t.Fatalf("the temporary file of another request is %q after /hard, want there", body)
			}
		})
	}
}

func startHardLimit(t *testing.T, mode string) (get func(path string) (int, string)) {
	t.Helper()
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "testdata/hard-limit/server.php")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_CONCURRENCY="+mode)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill() // a thread that waits for the lock never ends
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	return func(path string) (int, string) {
		resp, err := client.Get("http://" + addr + path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return 0, ""
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Errorf("%s: %v", path, err)
		}
		return resp.StatusCode, string(body)
	}
}

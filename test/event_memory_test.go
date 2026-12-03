package test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A request that PHP's memory_limit has no room for fails alone: it gets a
// 500, as a script that runs out of memory gets under PHP-FPM, and the
// thread goes on with the requests it holds. Decoding such a request used
// to be a fatal error in the thread's loop, which ended every request on
// the thread, and where a script is served in C, between two PHP requests,
// it ended the process.
func TestRequestPastMemoryLimitFailsAlone(t *testing.T) {
	needsMemoryLimit(t)
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("memory_limit = 8M\npost_max_size = 64M\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte{'x'}, 24<<20)
	post := func(t *testing.T, url string) {
		t.Helper()
		resp, err := http.Post(url, "application/octet-stream", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("a body of %d MiB under a memory_limit of 8M: status %d, want 500", len(body)>>20, resp.StatusCode)
		}
	}
	t.Run("fibers", func(t *testing.T) {
		addr := freeAddr()
		base := startScripts(t, addr, []string{"../examples/greeter/server.php", "--threads", "1", "--offload-threads", "1", "--php-ini", ini},
			[]string{"CAIRO_HTTP=" + addr, "CAIRO_GRPC=" + freeAddr()})
		waiting := make(chan int, 1)
		go func() {
			resp, err := http.Get(base + "/sleep?seconds=1")
			if err != nil {
				waiting <- 0
				return
			}
			resp.Body.Close()
			waiting <- resp.StatusCode
		}()
		time.Sleep(200 * time.Millisecond) // the first request is asleep on the thread
		post(t, base+"/upload")
		if status := <-waiting; status != http.StatusOK {
			t.Fatalf("the request that waited on the same thread ended with status %d", status)
		}
	})
	t.Run("a script served in C", func(t *testing.T) {
		addr := freeAddr()
		base := startScripts(t, addr, []string{"../examples/classic/site", "--listen", addr, "--threads", "1", "--offload-threads", "1", "--php-ini", ini}, nil)
		// The thread serves in C from its second request on.
		for _, when := range []string{"before", "after"} {
			resp, err := http.Get(base + "/index.php")
			if err != nil {
				t.Fatalf("the server %s it: %v", when, err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("the server %s it: status %d", when, resp.StatusCode)
			}
			if when == "before" {
				post(t, base+"/index.php")
			}
		}
	})
}

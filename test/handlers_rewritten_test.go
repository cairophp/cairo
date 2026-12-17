package test

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// An extension that writes its table of handlers again for every object it
// makes (phpredis does) has a moment in which the table is PHP's own: no
// offset, PHP's free handler. A PHP thread that freed an object in that
// moment, while another made one, skipped the extension's free handler and
// freed memory that was never allocated, and the server died. The objects of
// such a class have a table that the binary owns, so every object that was
// made is freed by its extension, whatever the other threads make meanwhile.
func TestHandlersWrittenForEveryObject(t *testing.T) {
	env := testExtension(t, "handlers")
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "testdata/handlers-ext/server.php", "--offload-threads", "1")
	cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+addr), env...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	get := func(path string) (string, error) {
		resp, err := http.Get("http://" + addr + path)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return string(body), err
	}
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}

	// Eight requests at a time keep both threads making and freeing.
	const requests, each = 8, 400
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := get(fmt.Sprintf("/churn?n=%d", each)); err != nil {
				t.Errorf("the server did not answer: %v", err)
			}
		}()
	}
	wg.Wait()
	body, err := get("/counts")
	if err != nil {
		t.Fatalf("the server did not answer: %v", err)
	}
	var counts struct{ Made, Freed int }
	decode(t, body, &counts)
	if counts.Made < requests*each || counts.Freed != counts.Made {
		t.Errorf("%d objects were made and %d were freed by their extension", counts.Made, counts.Freed)
	}
}

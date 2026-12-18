package test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A folder served in classic mode on one thread: a request that waits for
// the thread, and whose client leaves while it waits, is not run, also when
// the thread already took it in (it answered the one before and works on
// after its answer).
func TestAPlainRequestWhoseClientLeftIsNotRun(t *testing.T) {
	dir := t.TempDir()
	mark := filepath.Join(t.TempDir(), "ran")
	for name, code := range map[string]string{
		"slow.php": `<?php echo "answered"; fastcgi_finish_request(); usleep(800000);`,
		"mark.php": `<?php file_put_contents(` + "'" + mark + "'" + `, "ran");`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	addr := freeAddr()
	base := startScripts(t, addr, []string{dir, "--listen", addr, "--threads", "1", "--offload-threads", "1"}, nil)
	if resp, err := http.Get(base + "/slow.php"); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
	}
	// The thread works on after its answer; this one waits, and its client
	// leaves before the thread is free.
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/mark.php", nil)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("the request was answered while the thread worked on after the one before")
	}
	time.Sleep(time.Second) // the thread is free again, and takes what is left
	if _, err := os.Stat(mark); err == nil {
		t.Error("the request whose client had left was run")
	}
}

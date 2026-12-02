package test

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// rssOf is the resident memory of process pid, in bytes.
func rssOf(t *testing.T, pid int) int64 {
	t.Helper()
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(status), "\n") {
		if rest, ok := strings.CutPrefix(line, "VmRSS:"); ok {
			kb, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return kb << 10
		}
	}
	t.Fatal("no VmRSS")
	return 0
}

// Requests whose clients leave while they wait for the thread take their
// bodies along: what stays in the queue for them is their id, while the
// thread is busy for as long as it likes.
func TestIsolatedQueuedBodiesLeaveWithTheirClients(t *testing.T) {
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "../examples/isolated/server.php", "--threads", "1", "--offload-threads", "1")
	// Go's heap keeps no more than a little garbage of the bodies it read, so
	// the process's growth is what is still held.
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "GOGC=10")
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
	base := "http://" + addr
	held := make(chan error, 1)
	go func() {
		resp, err := http.Get(base + "/hold?ms=5000")
		if err == nil {
			resp.Body.Close()
		}
		held <- err
	}()
	time.Sleep(200 * time.Millisecond) // it has the thread
	before := rssOf(t, cmd.Process.Pid)

	const bodies, size = 64, 4 << 20
	body := bytes.Repeat([]byte{'x'}, size)
	work := make(chan struct{}, bodies)
	for i := 0; i < bodies; i++ {
		work <- struct{}{}
	}
	close(work)
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range work {
				ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
				req, _ := http.NewRequestWithContext(ctx, "POST", base+"/form", bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/octet-stream")
				if resp, err := http.DefaultClient.Do(req); err == nil {
					resp.Body.Close()
					t.Error("a request queued behind the held thread was answered")
				}
				cancel()
			}
		}()
	}
	wg.Wait()
	time.Sleep(200 * time.Millisecond) // the last ones have left
	grown := rssOf(t, cmd.Process.Pid) - before
	t.Logf("%d bodies of %d MiB that left the queue: the process grew %d MiB", bodies, size>>20, grown>>20)
	if grown > bodies*size/2 {
		t.Errorf("the process grew %d MiB while %d MiB of bodies left the queue", grown>>20, bodies*size>>20)
	}
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(base + "/hold?ms=0")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

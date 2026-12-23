package test

import (
	"bufio"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The static binary on musl allocates with mimalloc, which gives memory that
// was freed back to the system only when Cairo asks it to
// (internal/core/alloc_trim.c): where a thread has ended, and every 10 s. Without that a server kept the buffers of a
// burst of large answers for good, and the memory of every PHP thread it
// replaced. Skipped where the binary allocates with something else.
func TestAllocatorGivesFreedMemoryBack(t *testing.T) {
	cmd := exec.Command(cairoBin, "php", "-r", "")
	cmd.Env = append(os.Environ(), "MIMALLOC_VERBOSE=1") // one of the options that its secure build still reads
	if verbose, _ := cmd.CombinedOutput(); !strings.Contains(string(verbose), "mimalloc") {
		t.Skip("the binary does not allocate with mimalloc")
	}
	t.Run("after a burst of large answers", func(t *testing.T) {
		pid, url := startAllocTrim(t, "0")
		for range 100 {
			fetchAll(t, url+"/hello")
		}
		time.Sleep(time.Second)
		before := allocatorKB(t, pid)
		load(t, url+"/big/1024", 16, 5*time.Second)
		after := allocatorKB(t, pid)
		backTo(t, pid, "the answers' buffers", before, after, allocTrimMargin)
	})
	t.Run("of the threads that were replaced", func(t *testing.T) {
		pid, url := startAllocTrim(t, "50")
		for range 100 {
			fetchAll(t, url+"/hello")
		}
		time.Sleep(time.Second)
		before := allocatorKB(t, pid)
		load(t, url+"/hello", 4, 10*time.Second)
		after := allocatorKB(t, pid)
		backTo(t, pid, "the replaced threads' memory", before, after, allocTrimMargin)
	})
}

// What the allocator may keep over what it held before the load, in kB.
// musl's kept 0.2 MB after the burst; mimalloc without the trims 20 MB after
// it and 30 MB after the threads were replaced.
const allocTrimMargin = 4 << 10

// startAllocTrim serves testdata/alloc-trim with threads replaced every
// maxRequests requests (0: never) and returns its process and its URL.
func startAllocTrim(t *testing.T, maxRequests string) (int, string) {
	t.Helper()
	addr := freeAddr()
	logs := &syncBuffer{}
	cmd := exec.Command(cairoBin, "serve", "testdata/alloc-trim/server.php")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_MAX_REQUESTS="+maxRequests)
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid, "http://" + addr
}

// load has clients fetch url, each one request after the other, for d.
func load(t *testing.T, url string, clients int, d time.Duration) {
	t.Helper()
	var wg sync.WaitGroup
	stop := time.Now().Add(d)
	for range clients {
		wg.Go(func() {
			for time.Now().Before(stop) {
				fetchAll(t, url)
			}
		})
	}
	wg.Wait()
}

func fetchAll(t *testing.T, url string) {
	resp, err := http.Get(url)
	if err != nil {
		t.Error(err)
		return
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil || resp.StatusCode != 200 {
		t.Errorf("GET %s: %d %v", url, resp.StatusCode, err)
	}
}

// backTo waits up to 30 s for the allocator's memory to be back under
// before plus margin.
func backTo(t *testing.T, pid int, what string, before, after, margin int) {
	t.Helper()
	now := after
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		if now = allocatorKB(t, pid); now <= before+margin {
			t.Logf("%s: %d kB before, %d after the load, %d now", what, before, after, now)
			return
		}
	}
	t.Errorf("%s stayed: %d kB before, %d after the load, %d 30 s later (at most %d)", what, before, after, now, before+margin)
}

// allocatorKB is the anonymous memory of the process's mappings that have
// no name, in kB: what the C allocator holds, and the threads' stacks. Go
// names its own (its heap grows with the load and goes back on Go's own
// time), and so do PHP's memory (zend_alloc) and the code on huge pages.
func allocatorKB(t *testing.T, pid int) int {
	t.Helper()
	f, err := os.Open("/proc/" + strconv.Itoa(pid) + "/smaps")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	kb, unnamed := 0, false
	for lines := bufio.NewScanner(f); lines.Scan(); {
		line := lines.Text()
		if fields := strings.Fields(line); len(fields) >= 5 && strings.Contains(fields[0], "-") && !strings.HasSuffix(fields[0], ":") {
			unnamed = len(fields) == 5 // address, permissions, offset, device, inode: no name
			continue
		}
		if rest, ok := strings.CutPrefix(line, "Anonymous:"); ok && unnamed {
			n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(rest), " kB"))
			if err != nil {
				t.Fatal(err)
			}
			kb += n
		}
	}
	return kb
}

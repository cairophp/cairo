package test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// timedGet asks for url and returns its status and how long the answer took.
func timedGet(t *testing.T, url string) (int, time.Duration) {
	t.Helper()
	start := time.Now()
	resp, err := http.Get(url)
	if err != nil {
		t.Error(err)
		return 0, time.Since(start)
	}
	resp.Body.Close()
	return resp.StatusCode, time.Since(start)
}

// A thread is given its next request once its request is over, not at the
// answer: while thread 1 runs what came after its answer for a second, a
// request that waits is taken by thread 2 as soon as thread 2 is free.
func TestRequestWaitsForAThreadWhoseRequestIsOver(t *testing.T) {
	addr := serveOverload(t, "2", "MODE=isolated", "MAX_QUEUE_WAIT=5")
	base := "http://" + addr
	held := make(chan int, 1)
	go func() { s, _ := work(context.Background(), addr, "hold", "400"); held <- s }() // thread 2, 400 ms
	time.Sleep(50 * time.Millisecond)
	if s, took := timedGet(t, base+"/after?ms=1000"); s != http.StatusOK || took > 300*time.Millisecond {
		t.Fatalf("the request that answers first: %d after %s", s, took.Round(time.Millisecond))
	}
	time.Sleep(50 * time.Millisecond)
	s, took := timedGet(t, base+"/work?ms=10")
	if s != http.StatusOK || took > 700*time.Millisecond {
		t.Errorf("the waiting request got %d after %s, want 200 once the first thread is free (about 300 ms), not after the other's second", s, took.Round(time.Millisecond))
	}
	if s := <-held; s != http.StatusOK {
		t.Errorf("the request that held a thread got %d", s)
	}
}

// The same for scripts that PHP serves as PHP-FPM does: what runs after
// fastcgi_finish_request() keeps the thread's next request in the queue.
func TestScriptAfterItsAnswerKeepsTheThreadsNextRequestQueued(t *testing.T) {
	dir := t.TempDir()
	scripts := map[string]string{
		"hold.php":  "<?php usleep(400000); echo 'held';",
		"after.php": "<?php echo 'answered'; fastcgi_finish_request(); usleep(1000000);",
		"quick.php": "<?php echo 'quick';",
	}
	for name, code := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", dir, "--threads", "2", "--listen", addr)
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
	held := make(chan int, 1)
	go func() { s, _ := timedGet(t, base+"/hold.php"); held <- s }()
	time.Sleep(50 * time.Millisecond)
	if s, took := timedGet(t, base+"/after.php"); s != http.StatusOK || took > 300*time.Millisecond {
		t.Fatalf("the script that answers first: %d after %s", s, took.Round(time.Millisecond))
	}
	time.Sleep(50 * time.Millisecond)
	if s, took := timedGet(t, base+"/quick.php"); s != http.StatusOK || took > 700*time.Millisecond {
		t.Errorf("the waiting request got %d after %s, want 200 once the first thread is free (about 300 ms)", s, took.Round(time.Millisecond))
	}
	if s := <-held; s != http.StatusOK {
		t.Errorf("the script that held a thread got %d", s)
	}
}

// After many requests that each run on after their answer, every thread's
// slot is free again, once and no more: two requests that each hold a
// thread for 400 ms run side by side, and a third one waits.
func TestEverySlotIsFreeOnceAfterABurst(t *testing.T) {
	addr := serveOverload(t, "2", "MODE=isolated", "MAX_QUEUE_WAIT=10")
	base := "http://" + addr
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			url := fmt.Sprintf("%s/work?name=b%d&ms=5", base, i)
			if i%2 == 0 {
				url = base + "/after?ms=30"
			}
			if s, _ := timedGet(t, url); s != http.StatusOK {
				t.Errorf("request %d of the burst got %d", i, s)
			}
		}()
	}
	wg.Wait()
	time.Sleep(100 * time.Millisecond) // the last one's code after its answer
	took := make(chan time.Duration, 3)
	for i := 0; i < 3; i++ {
		go func() {
			start := time.Now()
			if s, _ := work(context.Background(), addr, "side", "400"); s != http.StatusOK {
				t.Errorf("a request after the burst got %d", s)
			}
			took <- time.Since(start)
		}()
	}
	var times []time.Duration
	for i := 0; i < 3; i++ {
		times = append(times, <-took)
	}
	fast, slow := 0, 0
	for _, d := range times {
		if d < 700*time.Millisecond {
			fast++
		} else {
			slow++
		}
	}
	if fast != 2 || slow != 1 {
		t.Errorf("three requests of 400 ms on two threads took %v: want two side by side and one after them", times)
	}
}

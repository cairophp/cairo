package test

import (
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A world whose arrays cannot grow as it leaves (an allocation past
// memory_limit, made by the tests' binary: probe.fail_world_room) is not
// left half moved: its statics hold its own values when the thread's PHP
// ends with the fatal error, none of them the declared one. The thread is
// replaced and the server goes on answering.
func TestAWorldThatCannotGrowIsNotLeftHalfMoved(t *testing.T) {
	needsNative(t)
	addr := freeAddr()
	logs := &syncBuffer{}
	cmd := exec.Command(cairoBin, "serve", "testdata/world-fault/server.php", "--threads", "1", "--offload-threads", "1")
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
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	if resp, err := client.Get("http://" + addr + "/fault"); err == nil {
		resp.Body.Close()
	}
	waitUntil(t, "the shutdown function's line", func() bool {
		return strings.Contains(logs.String(), "statics at the end: ")
	})
	line := logs.String()[strings.Index(logs.String(), "statics at the end: "):]
	if end := strings.IndexAny(line, "\"\n"); end > 0 {
		line = line[:end]
	}
	if want := "statics at the end: " + strings.TrimSuffix(strings.Repeat("w,", 40), ","); line != want {
		t.Errorf("%s\nwant %s", line, want)
	}
	if !strings.Contains(logs.String(), "growing a world, made by a test") {
		t.Error("the log tells nothing of the fatal error")
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		if resp, err := client.Get("http://" + addr + "/ok"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("no thread answered after the fatal error")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

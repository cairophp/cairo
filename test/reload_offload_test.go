package test

import (
	"strings"
	"syscall"
	"testing"
)

// A reload tells an offload thread to end after the jobs it holds. One whose
// job ends it with a fatal error first is a thread that stopped unexpectedly,
// once; the thread after it ends because it was told to, which is no error.
func TestReloadWhileAnOffloadJobIsDoomed(t *testing.T) {
	needsMemoryLimit(t)
	app := serveReload(t, "testdata/reload-offload", nil, "--threads", "1")
	answer := make(chan string, 1)
	go func() {
		_, body := app.get("/doomed")
		answer <- body
	}()
	waitUntil(t, "the job begins", func() bool { _, n := app.get("/begun"); return n == "1" })
	if err := app.cmd.Process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	if got := <-answer; got != "the thread died" {
		t.Errorf("/doomed: %q", got)
	}
	const died = "php thread stopped unexpectedly"
	waitUntil(t, died, func() bool { return strings.Contains(app.logs.String(), died) })
	// Two threads later the pool works, and the log has one death.
	for range 5 {
		if code, body := app.get("/job"); code != 200 || body != "enod" {
			t.Fatalf("/job: %d %q", code, body)
		}
	}
	if all := app.logs.String(); strings.Count(all, died) != 1 || strings.Count(all, "php thread restarted") > 1 {
		t.Errorf("want one thread that stopped unexpectedly:\n%s", all)
	}
}

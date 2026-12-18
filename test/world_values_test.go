package test

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// A world that does not run keeps only the values that are not the declared
// ones. What that must get right, checked from inside by the server: values
// close to the declared ones (an int that differs past 32 bits, minus zero,
// an array and a string changed in place), values set back to the declared
// ones, a reference to a static, an uninitialized static, the object the
// thread had at boot, 20 worlds of 70 values that switch while they wait,
// and a world that is gone. Twice: the second round finds what the first
// left with the thread.
func TestWorldsKeepWhatDiffersFromTheDeclaration(t *testing.T) {
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "testdata/world-values/server.php", "--threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr)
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
	for round := range 2 {
		var got struct {
			Failed []string
			Checks int
		}
		decode(t, fetchBody(t, "http://"+addr+"/values"), &got)
		if len(got.Failed) > 0 || got.Checks < 39 {
			t.Errorf("round %d: %d checks, failed: %q", round, got.Checks, got.Failed)
		}
	}
}

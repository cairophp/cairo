package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An app that names no number of offload threads does not boot on them at
// the start: an offload thread runs server.php when its first job comes, and
// keeps what it loaded for the jobs after. With a number named, they boot
// at the start as the request threads do.
func TestOffloadThreadBootsAtItsFirstJob(t *testing.T) {
	log := filepath.Join(t.TempDir(), "boots")
	boots := func() int {
		t.Helper()
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(b), "\n")
	}

	fetch := serveSupervise(t, []string{"--threads", "1"}, "CAIRO_BOOT_LOG="+log)
	_, request := fetch("/boot")
	// The declaration and the one request thread, however many CPUs there are.
	if n := boots(); n != 2 {
		t.Fatalf("server.php ran %d times before any job, want 2: the offload threads were to wait", n)
	}
	code, first := fetch("/offload/boot")
	if code != 200 || first == "" || first == request {
		t.Fatalf("/offload/boot: %d %q, want 200 from another thread than %q", code, first, request)
	}
	if code, second := fetch("/offload/boot"); code != 200 || second != first {
		t.Fatalf("/offload/boot again: %d %q, want the thread that booted for the first job, %q", code, second, first)
	}
	if n := boots(); n != 3 {
		t.Fatalf("server.php ran %d times after two jobs in a row, want 3: one offload thread had a job", n)
	}

	os.Remove(log)
	serveSupervise(t, []string{"--threads", "1", "--offload-threads", "2"}, "CAIRO_BOOT_LOG="+log)
	if n := boots(); n != 4 {
		t.Fatalf("server.php ran %d times at the start with --offload-threads 2, want 4", n)
	}
}

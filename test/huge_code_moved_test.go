package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// With CAIRO_TEST_MOVED_CODE the suite runs a copy of the binary that the
// kernel maps no huge page of, so its servers run code that moved. Without
// the check a kernel that maps a fresh file's code as huge pages by itself
// would have every test run code that stayed, and nobody would know.
func TestTheSuiteRunsCodeThatMoved(t *testing.T) {
	if os.Getenv("CAIRO_TEST_MOVED_CODE") == "" {
		t.Skip("CAIRO_TEST_MOVED_CODE is not set")
	}
	needsHugeCode(t)
	c := codeOf(t, smapsOf(t, suitePid), cairoBin)
	if c.moved < hugePage>>10 {
		t.Fatalf("%d kB of the code of the suite's server moved, want 2 MiB at least (%d kB of the file are mapped as huge pages)", c.moved, c.fileHuge)
	}
}

// Where PHP is a library of its own (a native build, the Debian image), its
// code moves as the binary's does.
func TestPHPLibraryCodeOnHugePages(t *testing.T) {
	needsHugeCode(t)
	lib := phpLibraryOf(t, smapsOf(t, suitePid))
	if lib == "" {
		t.Skip("PHP is in the binary")
	}
	// A copy that the kernel has no huge page of, found before the one the
	// binary names.
	copied := copyInPieces(t, lib, 4096)
	env := []string{"LD_LIBRARY_PATH=" + filepath.Dir(copied)}
	smaps := smapsOf(t, serveWithPages(t, copyOfBinary(t, 4096), env, os.Stderr))
	if got := phpLibraryOf(t, smaps); got != copied {
		t.Skipf("the server loaded %s, not the copy: the binary names PHP's directory in a way that comes first", got)
	}
	c := codeOf(t, smaps, copied)
	if c.moved < hugePage>>10 {
		t.Fatalf("%d kB of PHP's code moved, want 2 MiB at least", c.moved)
	}
	if most := codeSize(t, copied) + 2*hugePage>>10; c.moved > most {
		t.Errorf("%d kB of PHP's library moved, more than its %d kB of code and two huge pages", c.moved, most-2*hugePage>>10)
	}
	off := smapsOf(t, serveWithPages(t, copyOfBinary(t, 4096), env, os.Stderr, "--huge-pages=false"))
	if c := codeOf(t, off, copied); c.moved != 0 {
		t.Errorf("%d kB of PHP's code moved with --huge-pages=false", c.moved)
	}
}

// phpLibraryOf is the file of PHP's library among a process's mappings, or
// "" where PHP is in the binary.
func phpLibraryOf(t *testing.T, smaps string) string {
	t.Helper()
	for _, m := range mappingsOf(t, smaps) {
		if strings.HasPrefix(filepath.Base(m.path), "libphp") {
			return m.path
		}
	}
	return ""
}

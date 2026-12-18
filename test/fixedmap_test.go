package test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The mmap() that the binary defines (internal/core/fixedmap.c) checks its
// arguments as libc's does before the system call: built here under another
// name, because a test binary has its libc's own.
func TestBinarysMmapChecksAsLibcDoes(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("the test needs a C compiler")
	}
	check := filepath.Join(t.TempDir(), "check")
	build := []string{"-O2", "-Wall", "-Werror", "-Dmmap=tested_mmap", "-I../internal/core",
		"-o", check, "testdata/fixedmap/check.c", "../internal/core/fixedmap.c"}
	if out, err := exec.Command(cc, build...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := exec.Command(check).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", strings.TrimSpace(string(out)))
}

package test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The memmove() and memcpy() that the static binary on musl brings
// (internal/sapi/memmove.c) copy what libc's would, for every length,
// alignment and overlap, and touch no byte outside: testdata/memmove/check.c
// makes each copy against pages that fault. The file is built here under
// other names, because a test binary has its libc's own; the routine is also
// under every other test that runs against the static binary, where each
// copy PHP makes goes through it.
func TestStaticMemmoveCopiesAsLibcDoes(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if runtime.GOARCH != "amd64" || err != nil {
		t.Skip("the routine is x86-64's, and the test needs a C compiler to build it")
	}
	dir := t.TempDir()
	flags := []string{"-O2", "-Wall", "-Wextra", "-Werror", "-DCAIRO_STATIC_MEMMOVE", "-Dmemmove=tested_memmove", "-Dmemcpy=tested_memcpy"}

	// The routine must call nothing: a compiler that made a call of memcpy()
	// of one of its loops would have it call itself.
	object := filepath.Join(dir, "memmove.o")
	build := append(append([]string{}, flags...), "-c", "-o", object, "../internal/sapi/memmove.c")
	if out, err := exec.Command(cc, build...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if nm, err := exec.LookPath("nm"); err == nil {
		out, err := exec.Command(nm, "-u", object).Output()
		if err != nil {
			t.Fatal(err)
		}
		if calls := strings.TrimSpace(string(out)); calls != "" {
			t.Fatalf("the routine calls out: %s", calls)
		}
	}

	check := filepath.Join(dir, "check")
	link := []string{"-O2", "-fno-builtin", "-o", check, "testdata/memmove/check.c", object}
	if out, err := exec.Command(cc, link...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := exec.Command(check).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", strings.TrimSpace(string(out)))
}

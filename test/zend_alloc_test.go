package test

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// noMemoryLimit reports whether PHP runs without its own memory manager
// (USE_ZEND_ALLOC=0, how a sanitizer build hands every allocation to the
// system): it then has no memory_limit, and an allocation that should end a
// request with a fatal error takes the machine's memory instead.
func noMemoryLimit() bool {
	return os.Getenv("USE_ZEND_ALLOC") == "0"
}

// needsMemoryLimit skips a test that counts on PHP's memory_limit.
func needsMemoryLimit(t *testing.T) {
	t.Helper()
	if noMemoryLimit() {
		t.Skip("USE_ZEND_ALLOC=0: PHP has no memory_limit")
	}
}

// hasHardLimit reports whether the binary's PHP has the hard memory limit
// (PHP 8.6, and the later releases of the branches before it). An older PHP
// has memory_limit alone: an allocation that no heap could hold ends there
// like any other that is too large, and for that error PHP itself drops what
// the script had written (php_error_cb() discards the output buffers).
func hasHardLimit(t *testing.T) bool {
	t.Helper()
	out, err := exec.Command(cairoBin, "php", "-r", `echo ini_get("memory_hard_limit_percent") === false ? "no" : "yes";`).Output()
	if err != nil {
		t.Fatalf("cairo php: %v", err)
	}
	return strings.TrimSpace(string(out)) == "yes"
}

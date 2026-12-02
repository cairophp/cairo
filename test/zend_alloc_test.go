package test

import (
	"os"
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
